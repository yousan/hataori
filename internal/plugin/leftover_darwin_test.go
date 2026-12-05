package plugin

import (
	"encoding/binary"
	"errors"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// These synthetic replies inject enumeration races, not captured OS output
// or native evidence that a real descriptor table changed during a sweep.
func TestHoldsDescriptorChanges(t *testing.T) {
	mark := fileID{dev: 7, ino: 42}
	for _, tc := range []struct {
		name      string
		scenario  string
		flags     uint32
		held      bool
		uncertain bool
		lists     int
	}{
		{"growth hides the mark", "growth", fRead, true, false, 2},
		{"every list is full", "full", fRead, false, true, 4},
		{"mark moves after EBADF", "move", fRead, true, false, 2},
		{"every pass has EBADF", "churn", fRead, false, true, 4},
		{"readable mark", "clean", fRead, true, false, 1},
		{"event only", "clean", fRead | unix.O_EVTONLY, false, false, 1},
		{"not readable", "clean", 0, false, false, 1},
		{"other file", "other", fRead, false, false, 1},
		{"match in full list", "full match", fRead, true, false, 1},
		{"match after closed descriptor", "closed then match", fRead, true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lists := 0
			previous := 0
			call := func(kind, pid, flavor int, arg uint64, buf []byte) (int, error) {
				if pid != 123 {
					t.Fatalf("pid = %d", pid)
				}
				if kind == procInfoCallPidinfo {
					if flavor != procPidListFDs {
						t.Fatalf("list flavor = %d", flavor)
					}
					if buf == nil {
						if tc.scenario == "growth" || tc.scenario == "full" || tc.scenario == "full match" {
							return sizeofProcFDInfo, nil
						}
						return 3 * sizeofProcFDInfo, nil
					}
					lists++
					if lists > 4 {
						t.Fatal("retry bound exceeded")
					}
					if tc.scenario == "growth" || tc.scenario == "full" {
						if lists > 1 && len(buf) <= previous {
							t.Fatal("full list buffer did not grow")
						}
					}
					previous = len(buf)
					count := 1
					if tc.scenario == "full" || (tc.scenario == "growth" && lists == 1) {
						count = len(buf) / sizeofProcFDInfo
					}
					if tc.scenario == "closed then match" {
						count = 2
					}
					for i := 0; i < count; i++ {
						fd := uint32(3)
						if tc.scenario == "closed then match" {
							fd += uint32(i)
						}
						binary.NativeEndian.PutUint32(buf[i*sizeofProcFDInfo:], fd)
						binary.NativeEndian.PutUint32(buf[i*sizeofProcFDInfo+4:], proxFDTypeVnode)
					}
					return count * sizeofProcFDInfo, nil
				}
				if kind != procInfoCallPidfdinfo || flavor != procPidFDVnodeInfo {
					t.Fatalf("unexpected call %d/%d", kind, flavor)
				}
				if tc.scenario == "churn" || (tc.scenario == "move" && lists == 1) || (tc.scenario == "closed then match" && arg == 3) {
					return 0, syscall.EBADF
				}
				clear(buf)
				binary.NativeEndian.PutUint32(buf[offsetOpenFlags:], tc.flags)
				binary.NativeEndian.PutUint32(buf[offsetVstDev:], uint32(mark.dev))
				ino := mark.ino
				if tc.scenario == "full" || tc.scenario == "other" || (tc.scenario == "growth" && lists == 1) {
					ino++
				}
				binary.NativeEndian.PutUint64(buf[offsetVstIno:], ino)
				return sizeofVnodeFDInfo, nil
			}
			held, err := holdsWithProcInfo(123, mark, call)
			if held != tc.held || (err != nil) != tc.uncertain {
				t.Fatalf("held = %v, err = %v; want held %v, uncertain %v", held, err, tc.held, tc.uncertain)
			}
			if lists != tc.lists {
				t.Fatalf("lists = %d, want %d", lists, tc.lists)
			}
		})
	}
}

func TestHoldsDescriptorErrors(t *testing.T) {
	for _, stage := range []string{"size", "list", "vnode"} {
		for _, failure := range []error{syscall.ESRCH, syscall.EPERM} {
			t.Run(stage+"/"+failure.Error(), func(t *testing.T) {
				call := func(kind, pid, flavor int, arg uint64, buf []byte) (int, error) {
					here := "vnode"
					if kind == procInfoCallPidinfo {
						here = "list"
						if buf == nil {
							here = "size"
						}
					}
					if here == stage {
						return 0, failure
					}
					if here == "size" {
						return 2 * sizeofProcFDInfo, nil
					}
					binary.NativeEndian.PutUint32(buf, 3)
					binary.NativeEndian.PutUint32(buf[4:], proxFDTypeVnode)
					return sizeofProcFDInfo, nil
				}
				held, err := holdsWithProcInfo(123, fileID{dev: 7, ino: 42}, call)
				if held {
					t.Fatal("error reported as match")
				}
				if errors.Is(failure, syscall.ESRCH) {
					if err != nil {
						t.Fatal(err)
					}
				} else if !errors.Is(err, failure) {
					t.Fatalf("err = %v, want %v", err, failure)
				}
			})
		}
	}
	t.Run("short vnode", func(t *testing.T) {
		held, err := holdsWithProcInfo(123, fileID{dev: 7, ino: 42}, func(kind, pid, flavor int, arg uint64, buf []byte) (int, error) {
			if buf == nil {
				return 2 * sizeofProcFDInfo, nil
			}
			if kind == procInfoCallPidfdinfo {
				return sizeofVnodeFDInfo - 1, nil
			}
			binary.NativeEndian.PutUint32(buf, 3)
			binary.NativeEndian.PutUint32(buf[4:], proxFDTypeVnode)
			return sizeofProcFDInfo, nil
		})
		if held || err == nil {
			t.Fatalf("held = %v, err = %v", held, err)
		}
	})
	t.Run("no mark", func(t *testing.T) {
		held, err := holdsWithProcInfo(123, fileID{}, func(int, int, int, uint64, []byte) (int, error) { t.Fatal("syscall without mark"); return 0, nil })
		if held || err != nil {
			t.Fatalf("held = %v, err = %v", held, err)
		}
	})
}
