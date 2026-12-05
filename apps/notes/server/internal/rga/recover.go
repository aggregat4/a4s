package rga

import (
	"cmp"
	"slices"
)

// MissingOperations returns operations that give d everything the saved
// state s holds and d lacks, for recovering a server's state from a
// device's after a restore (notes-spec §5.8). Applied to d, in order, they
// leave d with the text of d and s merged.
//
// Inserts keep the actor, sequence and Lamport value they were made with,
// so an insert the server still has is the same operation and is stored
// once. The elements of one insert are found again by their actor and
// Lamport value, which they share. A state does not record who deleted an
// element, so the deletes d lacks come as one operation by `deleter`, which
// must be an actor of its own.
func (d *Document) MissingOperations(s State, deleter string) ([]Operation, error) {
	other, err := LoadState("", s)
	if err != nil {
		return nil, err
	}
	type key struct {
		actor   string
		lamport int64
	}
	var ops []Operation
	open := map[key]int{} // the insert in ops that an element may continue
	last := map[key]ElementID{}
	for _, el := range other.walk() {
		if _, ok := d.elements[el.id]; ok {
			continue
		}
		k := key{el.id.ActorID, el.lamport}
		if i, ok := open[k]; ok && el.after == last[k] && el.id.Sequence == last[k].Sequence+1 {
			ops[i].Text += string(el.value)
			last[k] = el.id
			continue
		}
		op := Operation{Type: OpInsert, ActorID: el.id.ActorID, SequenceStart: el.id.Sequence, Text: string(el.value), Lamport: el.lamport}
		if !el.after.IsRoot() {
			after := el.after
			op.After = &after
		}
		open[k] = len(ops)
		last[k] = el.id
		ops = append(ops, op)
	}
	known := map[string]bool{}
	for _, op := range d.pending {
		known[op.ID()] = true
	}
	for _, op := range other.pending {
		if _, ok := d.elements[ElementID{ActorID: op.ActorID, Sequence: op.SequenceStart}]; !ok && !known[op.ID()] {
			ops = append(ops, op)
		}
	}
	var targets []ElementID
	for id := range other.deletedIDs {
		if !d.deletedIDs[id] {
			targets = append(targets, id)
		}
	}
	if len(targets) > 0 {
		slices.SortFunc(targets, func(a, b ElementID) int {
			return cmp.Or(cmp.Compare(a.ActorID, b.ActorID), cmp.Compare(a.Sequence, b.Sequence))
		})
		ops = append(ops, Operation{Type: OpDelete, ActorID: deleter, Sequence: 1, Targets: targets, Lamport: max(d.maxLamport, other.maxLamport, 1)})
	}
	return ops, nil
}
