package rga

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"
)

// StateFormat is the version of the saved state format (spec §4).
const StateFormat = 1

// State is the saved form of a Document (spec §4). Actor ids are listed once
// in Actors and referred to by index. Elements are grouped into runs in
// canonical walk order.
type State struct {
	Format     int         `json:"format"`
	Lamport    int64       `json:"lamport"`
	Actors     []string    `json:"actors"`
	Runs       []Run       `json:"runs"`
	DeletedIDs []ActorRef  `json:"deletedIds"`
	Pending    []Operation `json:"pending"`
}

// Run is a chain of elements that follow each other in canonical order: each
// element after the first is inserted after the previous one, by the same
// actor, with the next sequence number, a Lamport value that grows by
// LamportStep (0 or 1), and the same deleted flag.
//
// It is serialized as the array
// [actor, sequence, afterActor, afterSequence, text, lamport, lamportStep, deleted]
// where afterActor is -1 and afterSequence 0 for the root, and deleted is 0
// or 1.
type Run struct {
	Actor       int
	Sequence    int64
	After       ActorRef
	Text        string
	Lamport     int64
	LamportStep int64
	Deleted     bool
}

// ActorRef is an element id whose actor is an index into State.Actors; -1 is
// the root. It is serialized as [actor, sequence].
type ActorRef struct {
	Actor    int
	Sequence int64
}

func (r Run) MarshalJSON() ([]byte, error) {
	deleted := 0
	if r.Deleted {
		deleted = 1
	}
	return json.Marshal([]any{r.Actor, r.Sequence, r.After.Actor, r.After.Sequence, r.Text, r.Lamport, r.LamportStep, deleted})
}

func (r *Run) UnmarshalJSON(data []byte) error {
	var deleted int
	fields := []any{&r.Actor, &r.Sequence, &r.After.Actor, &r.After.Sequence, &r.Text, &r.Lamport, &r.LamportStep, &deleted}
	if err := unmarshalTuple(data, fields); err != nil {
		return fmt.Errorf("rga run: %w", err)
	}
	if deleted != 0 && deleted != 1 {
		return errors.New("rga run: deleted must be 0 or 1")
	}
	r.Deleted = deleted == 1
	return nil
}

func (a ActorRef) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{a.Actor, a.Sequence})
}

func (a *ActorRef) UnmarshalJSON(data []byte) error {
	if err := unmarshalTuple(data, []any{&a.Actor, &a.Sequence}); err != nil {
		return fmt.Errorf("rga id: %w", err)
	}
	return nil
}

func unmarshalTuple(data []byte, fields []any) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if len(raw) != len(fields) {
		return fmt.Errorf("want %d fields, got %d", len(fields), len(raw))
	}
	for i, f := range fields {
		if err := json.Unmarshal(raw[i], f); err != nil {
			return fmt.Errorf("field %d: %w", i, err)
		}
	}
	return nil
}

// ExportState returns the saved form of the document.
func (d *Document) ExportState() State {
	s := State{
		Format:     StateFormat,
		Lamport:    d.maxLamport,
		Actors:     []string{},
		Runs:       []Run{},
		DeletedIDs: []ActorRef{},
		Pending:    slices.Clone(d.pending),
	}
	if s.Pending == nil {
		s.Pending = []Operation{}
	}
	slices.SortFunc(s.Pending, func(a, b Operation) int {
		return cmp.Or(cmp.Compare(a.ActorID, b.ActorID), cmp.Compare(a.SequenceStart, b.SequenceStart))
	})
	index := map[string]int{}
	actor := func(id string) int {
		i, ok := index[id]
		if !ok {
			i = len(s.Actors)
			index[id] = i
			s.Actors = append(s.Actors, id)
		}
		return i
	}
	ref := func(id ElementID) ActorRef {
		if id.IsRoot() {
			return ActorRef{Actor: -1}
		}
		return ActorRef{Actor: actor(id.ActorID), Sequence: id.Sequence}
	}

	var prev *element
	var runeBuf []rune
	flush := func() {
		if len(runeBuf) > 0 {
			s.Runs[len(s.Runs)-1].Text = string(runeBuf)
			runeBuf = runeBuf[:0]
		}
	}
	for _, el := range d.walk() {
		if prev != nil && continuesRun(prev, el, s.Runs[len(s.Runs)-1].LamportStep, len(runeBuf)) {
			if len(runeBuf) == 1 {
				s.Runs[len(s.Runs)-1].LamportStep = el.lamport - prev.lamport
			}
			runeBuf = append(runeBuf, el.value)
			prev = el
			continue
		}
		flush()
		s.Runs = append(s.Runs, Run{
			Actor:    actor(el.id.ActorID),
			Sequence: el.id.Sequence,
			After:    ref(el.after),
			Lamport:  el.lamport,
			Deleted:  el.deleted,
		})
		runeBuf = append(runeBuf, el.value)
		prev = el
	}
	flush()

	var missing []ElementID
	for id := range d.deletedIDs {
		if _, ok := d.elements[id]; !ok {
			missing = append(missing, id)
		}
	}
	slices.SortFunc(missing, func(a, b ElementID) int {
		return cmp.Or(cmp.Compare(a.ActorID, b.ActorID), cmp.Compare(a.Sequence, b.Sequence))
	})
	for _, id := range missing {
		s.DeletedIDs = append(s.DeletedIDs, ref(id))
	}
	return s
}

// continuesRun reports whether el extends the run that ends with prev. A run
// of one element has no Lamport step yet, so it accepts a step of 0 or 1.
func continuesRun(prev, el *element, step int64, runLength int) bool {
	if el.after != prev.id || el.id.ActorID != prev.id.ActorID || el.id.Sequence != prev.id.Sequence+1 || el.deleted != prev.deleted {
		return false
	}
	d := el.lamport - prev.lamport
	if runLength == 1 {
		return d == 0 || d == 1
	}
	return d == step
}

// LoadState rebuilds a document from its saved form, bound to actorID. It
// does not rely on the order of the runs.
func LoadState(actorID string, s State) (*Document, error) {
	if s.Format != StateFormat {
		return nil, fmt.Errorf("rga state: unsupported format %d", s.Format)
	}
	d := NewDocument(actorID)
	d.maxLamport = s.Lamport
	resolve := func(r ActorRef) (ElementID, error) {
		if r.Actor == -1 {
			return RootID(), nil
		}
		if r.Actor < 0 || r.Actor >= len(s.Actors) {
			return ElementID{}, fmt.Errorf("rga state: actor index %d out of range", r.Actor)
		}
		return ElementID{ActorID: s.Actors[r.Actor], Sequence: r.Sequence}, nil
	}
	for _, run := range s.Runs {
		first, err := resolve(ActorRef{Actor: run.Actor, Sequence: run.Sequence})
		if err != nil || first.IsRoot() {
			return nil, fmt.Errorf("rga state: bad run actor %d", run.Actor)
		}
		after, err := resolve(run.After)
		if err != nil {
			return nil, err
		}
		if !utf8.ValidString(run.Text) || run.Text == "" {
			return nil, errors.New("rga state: run text must be valid, non-empty UTF-8")
		}
		i := int64(0)
		for _, r := range run.Text {
			id := ElementID{ActorID: first.ActorID, Sequence: first.Sequence + i}
			el := &element{id: id, after: after, value: r, lamport: run.Lamport + i*run.LamportStep, deleted: run.Deleted}
			d.elements[id] = el
			d.addChild(after, el)
			if el.deleted {
				d.deletedIDs[id] = true
			}
			d.maxLamport = max(d.maxLamport, el.lamport)
			if id.ActorID == actorID {
				d.nextSequence = max(d.nextSequence, id.Sequence+1)
			}
			after = id
			i++
		}
	}
	for _, r := range s.DeletedIDs {
		id, err := resolve(r)
		if err != nil {
			return nil, err
		}
		if !id.IsRoot() {
			d.deletedIDs[id] = true
		}
	}
	for _, op := range s.Pending {
		d.pending = append(d.pending, op)
		d.maxLamport = max(d.maxLamport, op.Lamport)
		if op.ActorID == actorID {
			d.nextSequence = max(d.nextSequence, op.SequenceStart+int64(len([]rune(op.Text))))
		}
	}
	return d, nil
}

// MergeState merges a saved state into the document, as if every operation
// that made it had been applied here (spec §4). The document keeps its actor
// and counters. On an invalid state it returns an error and changes nothing.
func (d *Document) MergeState(s State) error {
	other, err := LoadState("", s)
	if err != nil {
		return err
	}
	var added []*element
	for id, el := range other.elements {
		if _, ok := d.elements[id]; !ok {
			added = append(added, &element{id: id, after: el.after, value: el.value, lamport: el.lamport, deleted: el.deleted})
		}
	}
	for _, el := range added {
		if el.after.IsRoot() {
			continue
		}
		_, here := d.elements[el.after]
		_, there := other.elements[el.after]
		if !here && !there {
			return errors.New("rga state: an element's anchor is missing")
		}
	}
	for _, el := range added {
		if d.deletedIDs[el.id] {
			el.deleted = true
		}
		d.elements[el.id] = el
	}
	for _, el := range added {
		d.addChild(el.after, el)
	}
	for id := range other.deletedIDs {
		d.deletedIDs[id] = true
		if el, ok := d.elements[id]; ok {
			el.deleted = true
		}
	}
	d.maxLamport = max(d.maxLamport, other.maxLamport)
	for _, op := range other.pending {
		d.apply(op)
	}
	d.drainPending()
	return nil
}
