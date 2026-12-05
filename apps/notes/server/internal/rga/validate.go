package rga

import "fmt"

// Validate checks an operation's shape: the fields its type needs are set.
// Whether it can be applied to a document is the merge's business.
func (op Operation) Validate() error {
	if op.ActorID == "" || op.Lamport < 1 {
		return fmt.Errorf("rga op: actorId and lamport are required")
	}
	switch op.Type {
	case OpInsert:
		// No after anchor means the start of the document.
		if op.SequenceStart < 1 || op.Text == "" {
			return fmt.Errorf("rga op: insert needs sequenceStart and text")
		}
	case OpDelete:
		if op.Sequence < 1 || len(op.Targets) == 0 {
			return fmt.Errorf("rga op: delete needs sequence and targets")
		}
	default:
		return fmt.Errorf("rga op: unknown type %q", op.Type)
	}
	return nil
}
