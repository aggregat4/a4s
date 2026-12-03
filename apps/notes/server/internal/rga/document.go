package rga

import (
	"cmp"
	"slices"
	"strings"
)

// element is the internal node form of Element, linked into the tree.
type element struct {
	id      ElementID
	after   ElementID
	value   rune
	lamport int64
	deleted bool
}

// siblingCompare orders children of the same parent: lamport descending,
// then actor id descending (spec §1). The sequence never takes part.
func siblingCompare(a, b *element) int {
	if a.lamport != b.lamport {
		return cmp.Compare(b.lamport, a.lamport)
	}
	return cmp.Compare(b.id.ActorID, a.id.ActorID)
}

// Document is one replica of a note's text, bound to the actor id used for
// the operations it creates. It is not safe for concurrent use.
type Document struct {
	actorID string

	elements map[ElementID]*element
	children map[ElementID][]*element // parent id -> children in sibling order

	deletedIDs     map[ElementID]bool // delete targets seen, whether or not the element exists
	appliedDeletes map[ElementID]bool // delete op ids (actor, sequence) already applied
	pending        []Operation        // inserts whose anchor is missing

	nextSequence int64
	maxLamport   int64
}

// NewDocument returns an empty replica bound to actorID.
func NewDocument(actorID string) *Document {
	return &Document{
		actorID:        actorID,
		elements:       make(map[ElementID]*element),
		children:       make(map[ElementID][]*element),
		deletedIDs:     make(map[ElementID]bool),
		appliedDeletes: make(map[ElementID]bool),
		nextSequence:   1,
	}
}

// Insert creates a local insert op after the given anchor (RootID() for the
// beginning of the document), applies it and returns it.
func (d *Document) Insert(after ElementID, text string) Operation {
	op := Operation{
		Type:          OpInsert,
		ActorID:       d.actorID,
		SequenceStart: d.nextSequence,
		Text:          text,
		Lamport:       d.maxLamport + 1,
	}
	if !after.IsRoot() {
		a := after
		op.After = &a
	}
	d.nextSequence += int64(len([]rune(text)))
	d.apply(op)
	return op
}

// Delete creates a local delete op for the given targets, applies it and
// returns it.
func (d *Document) Delete(targets []ElementID) Operation {
	op := Operation{
		Type:     OpDelete,
		ActorID:  d.actorID,
		Sequence: d.nextSequence,
		Targets:  targets,
		Lamport:  d.maxLamport + 1,
	}
	d.nextSequence++
	d.apply(op)
	return op
}

// ApplyRemote incorporates an operation from another replica. It is
// idempotent. Inserts whose anchor is missing are buffered until the anchor
// arrives; deletes never need buffering.
func (d *Document) ApplyRemote(op Operation) {
	d.apply(op)
}

func (d *Document) apply(op Operation) {
	switch op.Type {
	case OpInsert:
		d.applyInsert(op)
	case OpDelete:
		d.applyDelete(op)
	default:
		return
	}
	d.maxLamport = max(d.maxLamport, op.Lamport)
	d.drainPending()
}

// applyInsert applies an insert, buffering it when its anchor does not exist
// yet. An op whose first element already exists is a duplicate.
func (d *Document) applyInsert(op Operation) {
	runes := []rune(op.Text)
	if len(runes) == 0 {
		return
	}
	if _, exists := d.elements[ElementID{ActorID: op.ActorID, Sequence: op.SequenceStart}]; exists {
		return
	}
	anchor := RootID()
	if op.After != nil {
		anchor = *op.After
	}
	if !anchor.IsRoot() {
		if _, exists := d.elements[anchor]; !exists {
			if !slices.ContainsFunc(d.pending, func(p Operation) bool { return p.ID() == op.ID() }) {
				d.pending = append(d.pending, op)
			}
			return
		}
	}
	prev := anchor
	for i, r := range runes {
		id := ElementID{ActorID: op.ActorID, Sequence: op.SequenceStart + int64(i)}
		el := &element{id: id, after: prev, value: r, lamport: op.Lamport, deleted: d.deletedIDs[id]}
		d.elements[id] = el
		d.addChild(prev, el)
		prev = id
	}
}

// applyDelete records the targets in the deleted-ids set and marks existing
// targets deleted. Deleting the root id is a no-op.
func (d *Document) applyDelete(op Operation) {
	opID := ElementID{ActorID: op.ActorID, Sequence: op.Sequence}
	if d.appliedDeletes[opID] {
		return
	}
	d.appliedDeletes[opID] = true
	for _, t := range op.Targets {
		if t.IsRoot() {
			continue
		}
		d.deletedIDs[t] = true
		if el, ok := d.elements[t]; ok {
			el.deleted = true
		}
	}
}

// drainPending applies buffered inserts whose anchor now exists, until a full
// pass applies nothing.
func (d *Document) drainPending() {
	for len(d.pending) > 0 {
		var remaining []Operation
		applied := false
		for _, op := range d.pending {
			if d.anchorExists(op) {
				d.applyInsert(op)
				applied = true
			} else {
				remaining = append(remaining, op)
			}
		}
		d.pending = remaining
		if !applied {
			return
		}
	}
}

func (d *Document) anchorExists(op Operation) bool {
	if op.After == nil || op.After.IsRoot() {
		return true
	}
	_, ok := d.elements[*op.After]
	return ok
}

// addChild links el under parent, keeping the children in sibling order.
func (d *Document) addChild(parent ElementID, el *element) {
	kids := d.children[parent]
	i, _ := slices.BinarySearchFunc(kids, el, siblingCompare)
	d.children[parent] = slices.Insert(kids, i, el)
}

// walk returns all elements, deleted ones included, in canonical order: a
// depth-first pre-order walk of the tree with children in sibling order.
func (d *Document) walk() []*element {
	out := make([]*element, 0, len(d.elements))
	var stack []*element
	pushChildren := func(parent ElementID) {
		for _, kid := range slices.Backward(d.children[parent]) {
			stack = append(stack, kid)
		}
	}
	pushChildren(RootID())
	for len(stack) > 0 {
		el := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		out = append(out, el)
		pushChildren(el.id)
	}
	return out
}

// VisibleText returns the text: the canonical walk without deleted elements.
func (d *Document) VisibleText() string {
	var b strings.Builder
	for _, el := range d.walk() {
		if !el.deleted {
			b.WriteRune(el.value)
		}
	}
	return b.String()
}

// Elements returns all elements, deleted ones included, in canonical order.
func (d *Document) Elements() []Element {
	els := d.walk()
	out := make([]Element, 0, len(els))
	for _, el := range els {
		out = append(out, Element{ID: el.id, After: el.after, Value: el.value, Lamport: el.lamport, Deleted: el.deleted})
	}
	return out
}

// ElementAtOffset returns the id of the element at the given visible
// code-point offset. ok is false when the offset is out of range.
func (d *Document) ElementAtOffset(offset int) (ElementID, bool) {
	if offset < 0 {
		return ElementID{}, false
	}
	i := 0
	for _, el := range d.walk() {
		if el.deleted {
			continue
		}
		if i == offset {
			return el.id, true
		}
		i++
	}
	return ElementID{}, false
}

// OffsetOfElement returns the visible code-point offset of an element. ok is
// false for unknown, root and deleted ids.
func (d *Document) OffsetOfElement(id ElementID) (int, bool) {
	i := 0
	for _, el := range d.walk() {
		if el.deleted {
			continue
		}
		if el.id == id {
			return i, true
		}
		i++
	}
	return 0, false
}

// Lamport returns the highest Lamport value the document has seen.
func (d *Document) Lamport() int64 { return d.maxLamport }

// PendingCount returns the number of buffered inserts whose anchor is
// missing.
func (d *Document) PendingCount() int { return len(d.pending) }
