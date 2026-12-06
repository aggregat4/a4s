package registry

import (
	"maps"
	"slices"
)

// MissingOperations returns operations that give r everything the saved
// state s holds and r lacks, for recovering a server's registry from a
// device's after a restore (notes-spec §5.8). Each keeps the stamp, so
// the actor and Lamport value, of the write it rebuilds: a write the
// server still has is the same operation and is stored once.
//
// A note restored after a purge is rebuilt as a createNote with the
// restore's stamp: a registry state does not hold the note's text, which
// the device's note states bring. If the server still has the purge, the
// note stays purged there until the device's next edit to it asks for a
// restore (notes-spec §4.5).
func (r *Registry) MissingOperations(s State) ([]Operation, error) {
	other, err := LoadState("", s)
	if err != nil {
		return nil, err
	}
	var ops []Operation
	for _, id := range slices.Sorted(maps.Keys(other.notes)) {
		n := other.notes[id]
		have := r.notes[id]
		if have == nil {
			have = &Note{}
		}
		op := func(typ string, st Stamp) Operation {
			return Operation{Type: typ, ActorID: st.Actor, Lamport: st.Lamport, NoteID: id}
		}
		if n.Exists() && (!have.Exists() || n.Origin.compare(have.Origin) < 0) {
			o := op(OpCreateNote, n.Origin)
			m := *n.Metadata
			o.Metadata = &m
			ops = append(ops, o)
		}
		if n.NoteDate.Stamp.compare(have.NoteDate.Stamp) > 0 {
			o := op(OpSetNoteDate, n.NoteDate.Stamp)
			o.Date = n.NoteDate.Value
			ops = append(ops, o)
		}
		if n.Filed.Stamp.compare(have.Filed.Stamp) > 0 {
			o := op(OpSetFiled, n.Filed.Stamp)
			o.Filed = n.Filed.Value
			ops = append(ops, o)
		}
		if n.Trashed.Stamp.compare(have.Trashed.Stamp) > 0 {
			o := op(OpSetTrashed, n.Trashed.Stamp)
			o.Trashed = n.Trashed.Value
			ops = append(ops, o)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(other.purged)) {
		st := other.purged[id]
		if p, ok := r.purged[id]; !ok || st.compare(p) > 0 {
			ops = append(ops, Operation{Type: OpPurgeNote, ActorID: st.Actor, Lamport: st.Lamport, NoteID: id})
		}
	}
	return ops, nil
}
