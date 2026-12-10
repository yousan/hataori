package supervisor

import (
	_ "embed"
	"strings"
)

//go:embed layer.md
var layerFile string

// Layer is hataori's layer: built in, versioned with hataori, and the
// first part of every launch's instructions (design, section 7.1, "Two
// layers"). Every launch gives it, a wake's included, so it is short. Its
// text is layer.md; testdata/layer.golden fixes it, since a change of it
// changes every launch.
var Layer = strings.TrimSuffix(layerFile, "\n")

// NotesIndex is the one note that a wake starts from, besides its own text,
// as the layer tells it; the supervisor keeps it within the size the layer
// names and opens its other notes by name when a wake needs them (#2147).
// Nothing in hataori enforces that size: the layer alone states it.
const NotesIndex = "notes/index.md"
