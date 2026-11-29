package surface

import "context"

// CommandFinisher is an optional Driver capability for dismissing a command's
// transient response after its result was delivered privately elsewhere.
// ref must be the Reply supplied with that command. Repeating the call is safe;
// an expired or already dismissed response needs no further action. Drivers
// keep any service credentials in memory, never in the reference.
type CommandFinisher interface {
	FinishCommand(ctx context.Context, ref MessageRef) error
}
