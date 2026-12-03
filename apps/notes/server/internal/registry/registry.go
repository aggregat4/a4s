// Package registry implements the notebook registry CRDT: which notes exist
// and every piece of note state that is not text (apps/notes/specs/
// notes-spec.md §4.4 and specs/registry-spec.md). It depends only on the
// standard library and the rga package, whose state a restore carries.
package registry

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/aggregat4/a4s/apps/notes/server/internal/rga"
)

// Operation types.
const (
	OpCreateNote  = "createNote"
	OpSetNoteDate = "setNoteDate"
	OpSetFiled    = "setFiled"
	OpSetTrashed  = "setTrashed"
	OpPurgeNote   = "purgeNote"
	OpRestoreNote = "restoreNote"
)

// Metadata is the capture metadata of a note, recorded once by createNote
// (notes-spec §4.3).
type Metadata struct {
	CreatedAt    string        `json:"createdAt"`
	TimeZone     string        `json:"timeZone"`
	Device       string        `json:"device"`
	Source       string        `json:"source"`
	Context      string        `json:"context"`
	Location     *Location     `json:"location,omitempty"`
	ImportedFrom *ImportedFrom `json:"importedFrom,omitempty"`
}

// Location is a coarse capture location.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// ImportedFrom identifies the file an imported note came from.
type ImportedFrom struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Stamp orders writes: by Lamport value, then by actor id.
type Stamp struct {
	Lamport int64
	Actor   string
}

func (s Stamp) compare(o Stamp) int {
	return cmp.Or(cmp.Compare(s.Lamport, o.Lamport), cmp.Compare(s.Actor, o.Actor))
}

func (s Stamp) MarshalJSON() ([]byte, error) { return json.Marshal([]any{s.Lamport, s.Actor}) }

func (s *Stamp) UnmarshalJSON(data []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || len(raw) != 2 {
		return fmt.Errorf("registry stamp: want [lamport, actor]")
	}
	if err := json.Unmarshal(raw[0], &s.Lamport); err != nil {
		return err
	}
	return json.Unmarshal(raw[1], &s.Actor)
}

// Register is a last-writer-wins register. A zero Stamp means never written.
type Register[T any] struct {
	Value T     `json:"value"`
	Stamp Stamp `json:"stamp"`
}

func (r *Register[T]) set(v T, s Stamp) {
	if s.compare(r.Stamp) > 0 {
		r.Value, r.Stamp = v, s
	}
}

// Operation is the wire format of a registry operation. Which fields are
// used depends on Type; see specs/registry-spec.md §2.
type Operation struct {
	Type              string
	ActorID           string
	Lamport           int64
	NoteID            string
	Metadata          *Metadata  // createNote, restoreNote
	Date              *string    // setNoteDate; nil unsets
	Filed             bool       // setFiled
	Trashed           bool       // setTrashed
	PurgedAtServerSeq int64      // restoreNote
	State             *rga.State // restoreNote
}

func (op Operation) stamp() Stamp { return Stamp{Lamport: op.Lamport, Actor: op.ActorID} }

func (op Operation) MarshalJSON() ([]byte, error) {
	m := map[string]any{"type": op.Type, "actorId": op.ActorID, "lamport": op.Lamport, "noteId": op.NoteID}
	switch op.Type {
	case OpCreateNote:
		m["metadata"] = op.Metadata
	case OpSetNoteDate:
		m["date"] = op.Date
	case OpSetFiled:
		m["filed"] = op.Filed
	case OpSetTrashed:
		m["trashed"] = op.Trashed
	case OpRestoreNote:
		m["purgedAtServerSeq"] = op.PurgedAtServerSeq
		m["metadata"] = op.Metadata
		m["state"] = op.State
	}
	return json.Marshal(m)
}

func (op *Operation) UnmarshalJSON(data []byte) error {
	var w struct {
		Type              string     `json:"type"`
		ActorID           string     `json:"actorId"`
		Lamport           int64      `json:"lamport"`
		NoteID            string     `json:"noteId"`
		Metadata          *Metadata  `json:"metadata"`
		Date              *string    `json:"date"`
		Filed             bool       `json:"filed"`
		Trashed           bool       `json:"trashed"`
		PurgedAtServerSeq int64      `json:"purgedAtServerSeq"`
		State             *rga.State `json:"state"`
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	*op = Operation(w)
	return nil
}

// Validate checks an operation's shape.
func (op Operation) Validate() error {
	if op.ActorID == "" || op.Lamport < 1 || op.NoteID == "" {
		return fmt.Errorf("registry op: actorId, lamport and noteId are required")
	}
	switch op.Type {
	case OpCreateNote:
		if op.Metadata == nil {
			return fmt.Errorf("registry op: createNote needs metadata")
		}
	case OpRestoreNote:
		if op.Metadata == nil || op.State == nil {
			return fmt.Errorf("registry op: restoreNote needs metadata and state")
		}
	case OpSetNoteDate, OpSetFiled, OpSetTrashed, OpPurgeNote:
	default:
		return fmt.Errorf("registry op: unknown type %q", op.Type)
	}
	return nil
}

// Note is the registry state of one note.
type Note struct {
	// Metadata is nil while only register writes for the note have arrived.
	Metadata *Metadata `json:"metadata"`
	// Origin is the stamp of the createNote or restoreNote that set Metadata.
	Origin   Stamp             `json:"origin"`
	NoteDate Register[*string] `json:"noteDate"`
	Filed    Register[bool]    `json:"filed"`
	Trashed  Register[bool]    `json:"trashed"`
}

// Exists reports whether the note has been created.
func (n *Note) Exists() bool { return n.Metadata != nil }

// Registry is one replica of the notebook registry, bound to the actor id
// used for the operations it creates. It is not safe for concurrent use.
type Registry struct {
	actorID string
	lamport int64
	notes   map[string]*Note
	purged  map[string]Stamp
}

// New returns an empty registry bound to actorID.
func New(actorID string) *Registry {
	return &Registry{actorID: actorID, notes: map[string]*Note{}, purged: map[string]Stamp{}}
}

func (r *Registry) local(op Operation) Operation {
	op.ActorID = r.actorID
	op.Lamport = r.lamport + 1
	r.Apply(op)
	return op
}

// Create adds a note.
func (r *Registry) Create(noteID string, m Metadata) Operation {
	return r.local(Operation{Type: OpCreateNote, NoteID: noteID, Metadata: &m})
}

// SetNoteDate sets the date a note is listed under; nil unsets it.
func (r *Registry) SetNoteDate(noteID string, date *string) Operation {
	return r.local(Operation{Type: OpSetNoteDate, NoteID: noteID, Date: date})
}

// SetFiled marks a note as sorted without a tag, or not.
func (r *Registry) SetFiled(noteID string, filed bool) Operation {
	return r.local(Operation{Type: OpSetFiled, NoteID: noteID, Filed: filed})
}

// SetTrashed moves a note to Trash or out of it.
func (r *Registry) SetTrashed(noteID string, trashed bool) Operation {
	return r.local(Operation{Type: OpSetTrashed, NoteID: noteID, Trashed: trashed})
}

// Purge removes a note from all devices.
func (r *Registry) Purge(noteID string) Operation {
	return r.local(Operation{Type: OpPurgeNote, NoteID: noteID})
}

// Restore brings a purged note back into Trash.
func (r *Registry) Restore(noteID string, purgedAtServerSeq int64, m Metadata, state rga.State) Operation {
	return r.local(Operation{Type: OpRestoreNote, NoteID: noteID, PurgedAtServerSeq: purgedAtServerSeq, Metadata: &m, State: &state})
}

// Apply incorporates an operation, local or remote. It is idempotent, and
// operations other than purge and restore commute.
func (r *Registry) Apply(op Operation) {
	r.lamport = max(r.lamport, op.Lamport)
	s := op.stamp()
	if p, ok := r.purged[op.NoteID]; ok {
		if op.Type != OpRestoreNote || s.compare(p) <= 0 {
			if op.Type == OpPurgeNote && s.compare(p) > 0 {
				r.purged[op.NoteID] = s
			}
			return
		}
	}
	switch op.Type {
	case OpCreateNote:
		n := r.note(op.NoteID)
		if n.Metadata == nil || s.compare(n.Origin) < 0 {
			m := *op.Metadata
			n.Metadata, n.Origin = &m, s
		}
	case OpSetNoteDate:
		r.note(op.NoteID).NoteDate.set(op.Date, s)
	case OpSetFiled:
		r.note(op.NoteID).Filed.set(op.Filed, s)
	case OpSetTrashed:
		r.note(op.NoteID).Trashed.set(op.Trashed, s)
	case OpPurgeNote:
		if n, ok := r.notes[op.NoteID]; ok && n.Exists() && s.compare(n.Origin) <= 0 {
			return
		}
		delete(r.notes, op.NoteID)
		r.purged[op.NoteID] = s
	case OpRestoreNote:
		delete(r.purged, op.NoteID)
		m := *op.Metadata
		n := &Note{Metadata: &m, Origin: s}
		n.Trashed.set(true, s)
		r.notes[op.NoteID] = n
	}
}

func (r *Registry) note(id string) *Note {
	n, ok := r.notes[id]
	if !ok {
		n = &Note{}
		r.notes[id] = n
	}
	return n
}

// Note returns the state of a note that has been created.
func (r *Registry) Note(id string) (Note, bool) {
	n, ok := r.notes[id]
	if !ok || !n.Exists() {
		return Note{}, false
	}
	return *n, true
}

// NoteIDs returns the ids of all created notes, sorted.
func (r *Registry) NoteIDs() []string {
	var ids []string
	for id, n := range r.notes {
		if n.Exists() {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Purged reports whether a note is purged.
func (r *Registry) Purged(id string) bool {
	_, ok := r.purged[id]
	return ok
}

// Lamport returns the highest Lamport value the registry has seen.
func (r *Registry) Lamport() int64 { return r.lamport }

// StateFormat is the version of the saved state format.
const StateFormat = 1

// State is the saved form of a Registry.
type State struct {
	Format  int              `json:"format"`
	Lamport int64            `json:"lamport"`
	Notes   map[string]*Note `json:"notes"`
	Purged  map[string]Stamp `json:"purged"`
}

// ExportState returns the saved form of the registry.
func (r *Registry) ExportState() State {
	s := State{Format: StateFormat, Lamport: r.lamport, Notes: map[string]*Note{}, Purged: maps.Clone(r.purged)}
	for id, n := range r.notes {
		c := *n
		s.Notes[id] = &c
	}
	return s
}

// LoadState rebuilds a registry from its saved form, bound to actorID.
func LoadState(actorID string, s State) (*Registry, error) {
	if s.Format != StateFormat {
		return nil, fmt.Errorf("registry state: unsupported format %d", s.Format)
	}
	r := New(actorID)
	r.lamport = s.Lamport
	for id, n := range s.Notes {
		if n == nil {
			return nil, fmt.Errorf("registry state: note %s is null", id)
		}
		c := *n
		r.notes[id] = &c
		for _, st := range []Stamp{c.Origin, c.NoteDate.Stamp, c.Filed.Stamp, c.Trashed.Stamp} {
			r.lamport = max(r.lamport, st.Lamport)
		}
	}
	for id, st := range s.Purged {
		r.purged[id] = st
		r.lamport = max(r.lamport, st.Lamport)
	}
	return r, nil
}
