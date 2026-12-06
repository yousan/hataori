package supervisor

import (
	"context"
	"errors"
	"slices"
)

// retainedReadSource describes the producer of retained text, never the
// thread's current conversation. The authorized caller must supply complete
// effective provenance (including inherited marks) for every contributing turn.
type retainedReadSource struct {
	Origin     WakeOrigin
	Provenance WakeProvenance
}

type retainedReadKind string

const (
	retainedReadTitle    retainedReadKind = "title"
	retainedReadOutput   retainedReadKind = "output"
	retainedReadQuestion retainedReadKind = "question"
	retainedReadChoice   retainedReadKind = "choice"
	retainedReadRequest  retainedReadKind = "request"
	retainedReadOutcome  retainedReadKind = "outcome"
)

// A segment is normalized text with all its producers, including titles or
// outcomes derived from another turn. Choices are separate choice segments.
type retainedReadSegment struct {
	Kind    retainedReadKind
	Text    string
	Sources []retainedReadSource
}

var errRetainedRead = errors.New("retained read: provenance or recording could not be verified")

// sequenceRetainedRead is an unwired read barrier, not authorization or a mark
// store. record must durably record the supplied source for the already
// authorized reader before returning nil; an uncertain write must return an
// error. For each segment containing outside text, ALL its sources are recorded
// before ANY render call, including rendering clean segments in a mixed batch.
// Entirely clean segments require no record callback. No text is returned on
// failure/cancellation. Recording may have succeeded partially and is never
// rolled back. Neither errors nor the recording callback receive retained text.
func sequenceRetainedRead(ctx context.Context, segments []retainedReadSegment,
	record func(context.Context, retainedReadSource) error,
	render func(context.Context, retainedReadSegment) (string, error),
) ([]string, error) {
	if ctx == nil || ctx.Err() != nil || len(segments) > 0 && render == nil {
		return nil, errRetainedRead
	}
	// Freeze caller-owned slices before callbacks can change them.
	input := slices.Clone(segments)
	for i := range input {
		input[i].Sources = slices.Clone(input[i].Sources)
	}
	seen := make(map[WakeOrigin]WakeProvenance)
	var recording []retainedReadSource
	for _, segment := range input {
		switch segment.Kind {
		case retainedReadTitle, retainedReadOutput, retainedReadQuestion, retainedReadChoice, retainedReadRequest, retainedReadOutcome:
		default:
			return nil, errRetainedRead
		}
		if len(segment.Sources) == 0 {
			return nil, errRetainedRead
		}
		outside := false
		for _, source := range segment.Sources {
			if source.Origin.Thread <= 0 || source.Origin.Turn <= 0 ||
				(source.Provenance != WakeClean && source.Provenance != WakeOutside) {
				return nil, errRetainedRead
			}
			if prior, ok := seen[source.Origin]; ok && prior != source.Provenance {
				return nil, errRetainedRead
			}
			seen[source.Origin] = source.Provenance
			outside = outside || source.Provenance == WakeOutside
		}
		if outside {
			recording = append(recording, segment.Sources...)
		}
	}
	if len(recording) > 0 && record == nil {
		return nil, errRetainedRead
	}
	for _, source := range recording {
		if ctx.Err() != nil {
			return nil, errRetainedRead
		}
		if record(ctx, source) != nil {
			return nil, errRetainedRead
		}
	}
	var out []string
	for _, segment := range input {
		if ctx.Err() != nil {
			return nil, errRetainedRead
		}
		text, err := render(ctx, segment)
		if err != nil || ctx.Err() != nil {
			return nil, errRetainedRead
		}
		out = append(out, text)
	}
	if ctx.Err() != nil {
		return nil, errRetainedRead
	}
	return out, nil
}
