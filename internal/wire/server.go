package wire

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Server serves the control API on a Unix socket. Only the OS user that
// runs the daemon may connect. A connection whose hello has no token is
// made as the instance's owner; one with a token the server issued is made
// as the caller the token was issued for, and one with any other token is
// refused.
type Server struct {
	API control.API // bound to the owner's Caller
	Log *slog.Logger
	// Peered, when set before Serve, is told of each connection on which
	// the daemon may send requests, once its hellos are exchanged: the API
	// the connection is bound to (API, or what its token was issued for)
	// and its Peer, whose Done is closed when it breaks or becomes a
	// stream. It must not block.
	Peered func(api control.API, p *Peer)
	// NotOwner, when set before Serve, is asked about the process at the
	// other end of a connection whose hello has no token, by its pid: a
	// name, such as a plugin's, when that process may not have the
	// owner's connection, else "". Such a connection is refused and
	// logged with the name. It guards against a client that forgot its
	// token; it is no boundary against a process of the same OS user,
	// which can leave what makes it known (design, section 7.3).
	NotOwner func(pid int) string

	uid    int // the OS user allowed to connect
	ln     *net.UnixListener
	path   string
	unlink sync.Once // removes path
	mu     sync.Mutex
	conns  map[net.Conn][32]byte // the hash of the token it presented; zero for none
	peers  map[*Peer]struct{}
	tokens map[[32]byte]control.API // by the hash of the token
}

// Listen creates the socket for the instance at root and returns a server
// that is ready to Serve.
func Listen(root string, api control.API, log *slog.Logger) (*Server, error) {
	path, err := SocketPath(root)
	if err != nil {
		return nil, err
	}
	pointer := filepath.Join(root, pointerFile)
	if path != filepath.Join(root, SocketFile) {
		if err := privateDir(filepath.Dir(path)); err != nil {
			return nil, err
		}
		if err := os.WriteFile(pointer, []byte(path+"\n"), 0o600); err != nil {
			return nil, fmt.Errorf("wire: record socket path: %w", err)
		}
	} else if err := os.Remove(pointer); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("wire: %w", err)
	}
	// The instance lock is held, so a socket file left here is stale.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("wire: remove stale socket: %w", err)
	}
	ln, err := listenPrivate(path)
	if err != nil {
		return nil, err
	}
	return &Server{API: api, Log: log, uid: os.Getuid(), ln: ln, path: path, conns: map[net.Conn][32]byte{}, peers: map[*Peer]struct{}{}, tokens: map[[32]byte]control.API{}}, nil
}

// listenPrivate listens on a Unix socket at path that nobody else can
// reach at a mode wider than 0600. It binds the socket in a new private
// directory next to path, sets its mode there and moves it into place.
// The umask would do it too, but the umask is the whole process's: a
// file another goroutine created meanwhile would get the socket's mode,
// and two overlapping calls could leave it set (#1665). The listener
// does not remove the socket when it closes; Close does.
func listenPrivate(path string) (*net.UnixListener, error) {
	dir := filepath.Dir(path)
	// Not longer than path itself: "/.lXXXX/s" is shorter than "/" and
	// the socket's file name, so MaxSocketPath still holds.
	var tmp string
	for i := 0; ; i++ {
		var b [2]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, fmt.Errorf("wire: %w", err)
		}
		tmp = filepath.Join(dir, fmt.Sprintf(".l%x", b))
		err := os.Mkdir(tmp, 0o700)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || i == 100 {
			return nil, fmt.Errorf("wire: %w", err)
		}
	}
	bound := filepath.Join(tmp, "s")
	defer os.Remove(tmp)
	defer os.Remove(bound) // gone once it is moved into place
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: bound, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("wire: listen: %w", err)
	}
	ln.SetUnlinkOnClose(false)
	if err := os.Chmod(bound, 0o600); err != nil {
		ln.Close()
		return nil, fmt.Errorf("wire: %w", err)
	}
	if err := os.Rename(bound, path); err != nil {
		ln.Close()
		return nil, fmt.Errorf("wire: %w", err)
	}
	return ln, nil
}

// privateDir makes dir, owned by this user and closed to others.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("wire: %w", err)
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("wire: %w", err)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || int(sys.Uid) != os.Getuid() || st.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("wire: %s is not a private directory of this user", dir)
	}
	return nil
}

// Path returns the socket's path.
func (s *Server) Path() string { return s.path }

// Serve accepts connections until ctx ends or Close is called.
func (s *Server) Serve(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		s.Close()
	}()
	for {
		c, err := s.ln.AcceptUnix()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return ctx.Err()
			}
			return fmt.Errorf("wire: accept: %w", err)
		}
		s.mu.Lock()
		s.conns[c] = [32]byte{}
		s.mu.Unlock()
		go func() {
			s.serveConn(ctx, c)
			s.mu.Lock()
			delete(s.conns, c)
			s.mu.Unlock()
			c.Close()
		}()
	}
}

// Close stops listening, closes every connection and removes the socket.
func (s *Server) Close() error {
	// Once: a later call must not remove the socket of a daemon that
	// listens on the same path by then.
	s.unlink.Do(func() { os.Remove(s.path) })
	err := s.ln.Close()
	s.DropConns()
	return err
}

// DropConns closes every open connection, as if the daemon had restarted.
func (s *Server) DropConns() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		c.Close()
	}
}

func (s *Server) serveConn(ctx context.Context, c *net.UnixConn) {
	enc := json.NewEncoder(c)
	// Read the client's hello before answering, so that a refusal reaches a
	// client that is still writing it. The hello must come quickly and be
	// short.
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	dec := json.NewDecoder(io.LimitReader(c, 4096))
	var h hello
	err := dec.Decode(&h)
	c.SetReadDeadline(time.Time{})
	if uid, perr := peerUID(c); perr != nil || uid != s.uid {
		s.Log.Warn("control connection refused", "peer_uid", uid, "err", perr)
		enc.Encode(hello{Version: Version, Error: "connection refused: not the instance's OS user"})
		return
	}
	if err != nil {
		return
	}
	// Whatever the hello's decoder read ahead belongs to the requests.
	input := bufio.NewReader(io.MultiReader(dec.Buffered(), c))
	dec = json.NewDecoder(input)
	if major(h.Version) != major(Version) {
		msg := versionError(h.Version, Version).Error()
		s.Log.Warn("control connection refused", "reason", msg)
		enc.Encode(hello{Version: Version, Error: msg})
		return
	}
	api := s.API
	if h.Token == "" && s.NotOwner != nil {
		// A pid that cannot be read refuses nothing: this is a guard
		// against a mistake, and an owner's command must keep working.
		if pid, perr := peerPID(c); perr == nil && pid > 0 {
			if who := s.NotOwner(pid); who != "" {
				s.Log.Warn("control connection refused", "reason", "no token, from a process of a plugin", "plugin", who, "pid", pid)
				enc.Encode(hello{Version: Version, Error: "connection refused: a plugin connects with its token (HATAORI_TOKEN), not as the owner"})
				return
			}
		}
	}
	if h.Token != "" {
		sum := sha256.Sum256([]byte(h.Token))
		s.mu.Lock()
		limited, ok := s.tokens[sum]
		if ok {
			s.conns[c] = sum // Revoke closes it
		}
		s.mu.Unlock()
		if !ok {
			// The token is not logged: it may be one that was revoked, or
			// mistyped from a live one.
			s.Log.Warn("control connection refused", "reason", "unknown token")
			enc.Encode(hello{Version: Version, Error: "connection refused: unknown token"})
			return
		}
		api = limited
	}
	if err := enc.Encode(hello{Version: Version}); err != nil {
		return
	}
	p := newPeer(c, func(ctx context.Context, op string, args json.RawMessage) (any, error) {
		return call(ctx, api, request{Op: op, Args: args})
	})
	s.mu.Lock()
	s.peers[p] = struct{}{}
	s.mu.Unlock()
	if s.Peered != nil {
		s.Peered(api, p)
	}
	var peerDecoder interface{ Decode(any) error } = dec
	if p.readLimit > 0 {
		peerDecoder = newRecordDecoder(io.MultiReader(dec.Buffered(), input), p.readLimit)
	}
	defer func() {
		s.mu.Lock()
		delete(s.peers, p)
		s.mu.Unlock()
	}()
	err = p.serve(ctx, peerDecoder, func(req request) bool {
		if req.Op != "Events" && req.Op != "Terminal" && req.Op != "OperateHost" {
			return false
		}
		s.mu.Lock()
		delete(s.peers, p) // the connection is a stream now
		s.mu.Unlock()
		// And takes no more requests of the daemon's: Done is closed before
		// the stream starts, not when it ends.
		p.close(io.EOF)
		if req.Op == "OperateHost" {
			operate(ctx, api, c, dec, enc, req)
		} else {
			stream(ctx, api, c, enc, req)
		}
		return true
	})
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
		s.Log.Warn("control connection", "err", err)
	}
}

// Peers returns the clients connected now, to send them requests. A
// connection that carries an event stream is not among them.
func (s *Server) Peers() []*Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Peer
	for p := range s.peers {
		out = append(out, p)
	}
	return out
}

// Issue makes a token that binds a connection to api, which the caller
// bound api to its Caller. The token is random, and the server keeps only
// its hash. A client presents it in its hello (DialToken).
func (s *Server) Issue(api control.API) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("wire: token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b[:])
	s.mu.Lock()
	s.tokens[sha256.Sum256([]byte(token))] = api
	s.mu.Unlock()
	return token, nil
}

// Restore binds token, which Issue made in an earlier run of the daemon, to
// api again, so that a client still running with it connects again after
// a restart. The caller read the token from where it kept it for that
// client, and bound api to the Caller it was issued for.
func (s *Server) Restore(token string, api control.API) error {
	if token == "" {
		return errors.New("wire: no token")
	}
	s.mu.Lock()
	s.tokens[sha256.Sum256([]byte(token))] = api
	s.mu.Unlock()
	return nil
}

// Revoke forgets token and closes the connections made with it. A token
// the server does not know changes nothing.
func (s *Server) Revoke(token string) {
	sum := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tokens, sum)
	for c, t := range s.conns {
		if t == sum {
			c.Close()
		}
	}
}

func call(ctx context.Context, api control.API, req request) (any, error) {
	op, ok := operations[req.Op]
	if !ok || op.run == nil {
		return nil, fmt.Errorf("wire: operation %q: %w", req.Op, ErrNotSupported)
	}
	return op.run(ctx, api, func(v any) error {
		if err := json.Unmarshal(req.Args, v); err != nil {
			return fmt.Errorf("wire: %s: bad arguments: %w", req.Op, err)
		}
		return nil
	})
}

// stream sends events, or terminal output, until the client goes away.
// Whatever the client sends on the stream is read and dropped.
func stream(ctx context.Context, api control.API, c net.Conn, enc *json.Encoder, req request) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var next func() (response, bool)
	switch req.Op {
	case "Events":
		var a eventsArgs
		if err := json.Unmarshal(req.Args, &a); err != nil {
			enc.Encode(response{ID: req.ID, Error: encodeError(err)})
			return
		}
		evs, err := api.Events(ctx, a.Filter, a.After)
		if err != nil {
			enc.Encode(response{ID: req.ID, Error: encodeError(err)})
			return
		}
		next = func() (response, bool) {
			e, ok := <-evs
			return response{ID: req.ID, Event: &e}, ok
		}
	case "Terminal":
		var a terminalArgs
		if err := json.Unmarshal(req.Args, &a); err != nil {
			enc.Encode(response{ID: req.ID, Error: encodeError(err)})
			return
		}
		chunks, err := api.Terminal(ctx, a.ID, a.Run, a.After)
		if err != nil {
			enc.Encode(response{ID: req.ID, Error: encodeError(err)})
			return
		}
		next = func() (response, bool) {
			ch, ok := <-chunks
			return response{ID: req.ID, Terminal: &ch}, ok
		}
	}
	if err := enc.Encode(response{ID: req.ID}); err != nil { // accepted
		return
	}
	go func() { // the client sends nothing more; EOF means it is gone
		io.Copy(io.Discard, c)
		cancel()
	}()
	for {
		resp, ok := next()
		if !ok {
			return
		}
		if err := enc.Encode(resp); err != nil {
			return
		}
	}
}
