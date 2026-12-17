package slack

import "context"

// Method keys of the two upload Web API calls, as the shared pacer knows them.
const (
	uploadAllocationMethod = "files.getUploadURLExternal"
	uploadCompletionMethod = "files.completeUploadExternal"
)

// pacedUploadWireIO composes injected upload callbacks with a workspace's
// shared pacer. Allocation and completion each obtain method admission (no
// channel key) before their one call; the byte transfer is not a Web API
// method and passes through unchanged, bounded by its existing contract. A nil
// callback stays nil, so attempt construction still refuses it.
//
// Each call is a single write: a refused or cancelled admission makes no call,
// and a lost, malformed or rate-limited result is never retried here. A
// returned response only ends the exchange; the attempt's decoder still decides
// what it means. The callbacks supply no headers, so no Retry-After or
// not-applied evidence is derived and no cooldown is published.
func pacedUploadWireIO(admission pacedAdmission, io uploadWireAttemptIO) uploadWireAttemptIO {
	return uploadWireAttemptIO{
		allocate: pacedUploadWireCall(admission, uploadAllocationMethod, io.allocate),
		transfer: io.transfer,
		complete: pacedUploadWireCall(admission, uploadCompletionMethod, io.complete),
	}
}

func pacedUploadWireCall(admission pacedAdmission, method string, call func(context.Context, []byte) (int, []byte, error)) func(context.Context, []byte) (int, []byte, error) {
	if call == nil {
		return nil
	}
	return func(ctx context.Context, request []byte) (int, []byte, error) {
		var status int
		var body []byte
		_, err := callPaced(ctx, admission, "", method, pacedWrite, 1, func(ctx context.Context) (pacedAttempt, error) {
			var err error
			status, body, err = call(ctx, request)
			if err != nil {
				return pacedAttempt{state: pacedUncertain}, err
			}
			return pacedAttempt{state: pacedSucceeded}, nil
		})
		if err != nil {
			return 0, nil, err
		}
		return status, body, nil
	}
}

// runPacedUploadWireBatch is runUploadWireBatch with every allocation and
// completion admitted by the shared pacer. The whole batch, including every
// file's display metadata, is validated before the first admission. Keep
// admission across calls and reconnects. Results and errors are those of
// runUploadWireBatch: only Result.Delivered is confirmed delivery, and the
// first unconfirmed file stops the batch.
func runPacedUploadWireBatch(ctx context.Context, admission pacedAdmission, req uploadWireBatchRequest, io uploadWireAttemptIO) ([]uploadBatchFileResult, error) {
	if admission == nil {
		return make([]uploadBatchFileResult, len(req.Files)), errPacedInvalid
	}
	return runUploadWireBatch(ctx, req, pacedUploadWireIO(admission, io))
}
