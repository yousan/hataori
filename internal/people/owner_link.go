package people

import (
	"errors"
	"maps"
	"slices"
)

// WithOwnerID returns an immutable copy associating a verified service ID with
// the existing owner. It never renames the owner or replaces another identity.
func (d *Directory) WithOwnerID(id string) (*Directory, error) {
	client, _, ok := Split(id)
	if d == nil || !ok || d.owner == "" || !d.Listed(d.owner) {
		return nil, errors.New("people: existing owner and verified service identity required")
	}
	if name, found := d.Resolve(id); found && name != d.owner {
		return nil, errors.New("people: service identity already belongs to another person")
	}
	for _, prior := range d.IDs(d.owner, client) {
		if Join(client, prior) != id {
			return nil, errors.New("people: existing owner service identity retained")
		}
	}
	// Copy every field so a new per-person annotation is carried over by
	// default; only the maps this copy changes or may share are cloned.
	copied := *d
	next := &copied
	next.byID = maps.Clone(d.byID)
	next.ids = maps.Clone(d.ids)
	next.automations = maps.Clone(d.automations)
	next.languages = maps.Clone(d.languages)
	next.ids[d.owner] = slices.Clone(d.ids[d.owner])
	if !slices.Contains(next.ids[d.owner], id) {
		next.ids[d.owner] = append(next.ids[d.owner], id)
	}
	next.byID[id] = d.owner
	return next, nil
}
