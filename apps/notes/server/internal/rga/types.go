// Package rga implements the sequence CRDT that holds the text of one note,
// per apps/notes/specs/rga-spec.md. It depends only on the standard library
// and knows nothing about HTTP, storage or editors.
package rga

import "strconv"

// ElementID uniquely identifies a text element. The zero value is the root
// (the beginning of the document); it is never a real element.
type ElementID struct {
	ActorID  string `json:"actorId"`
	Sequence int64  `json:"sequence"`
}

// RootID returns the zero ElementID, the implicit anchor at the beginning of
// the document.
func RootID() ElementID { return ElementID{} }

// IsRoot reports whether id is the root (zero) id.
func (id ElementID) IsRoot() bool { return id.ActorID == "" && id.Sequence == 0 }

// Operation is the wire format of an RGA operation (spec §2). Insert ops use
// SequenceStart, After and Text; delete ops use Sequence and Targets.
type Operation struct {
	Type          string      `json:"type"`
	ActorID       string      `json:"actorId"`
	SequenceStart int64       `json:"sequenceStart,omitempty"`
	After         *ElementID  `json:"after,omitempty"`
	Text          string      `json:"text,omitempty"`
	Sequence      int64       `json:"sequence,omitempty"`
	Targets       []ElementID `json:"targets,omitempty"`
	Lamport       int64       `json:"lamport"`
}

// Operation types.
const (
	OpInsert = "insert"
	OpDelete = "delete"
)

// ID returns the operation identity used for idempotence:
// "actorId:sequenceStart" for inserts, "actorId:sequence" for deletes.
func (op Operation) ID() string {
	if op.Type == OpDelete {
		return op.ActorID + ":" + strconv.FormatInt(op.Sequence, 10)
	}
	return op.ActorID + ":" + strconv.FormatInt(op.SequenceStart, 10)
}

// Element is one text element: exactly one Unicode code point plus its CRDT
// metadata. Deleted elements stay in the tree and may have children.
type Element struct {
	ID      ElementID
	After   ElementID
	Value   rune
	Lamport int64
	Deleted bool
}
