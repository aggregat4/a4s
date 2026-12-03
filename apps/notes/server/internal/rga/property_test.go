package rga

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// Seeded property tests per specs/rga-spec.md §8. Each iteration lets three
// actors edit concurrently, where an editing actor now and then ends its
// session: it saves its state and continues as a fresh actor loaded from
// it, as a new browser tab would. The ops are then delivered to three
// replicas in shuffled orders with duplicates, which must converge.

var propertySeeds = [...]uint64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}

const (
	propertyEditors  = 3
	propertyOps      = 150
	propertyReplicas = 3
)

var propertyAlphabet = []rune("abcd ef\ngh👍🎉é中x")

func randomText(r *rand.Rand) string {
	runes := make([]rune, 1+r.IntN(5))
	for i := range runes {
		runes[i] = propertyAlphabet[r.IntN(len(propertyAlphabet))]
	}
	return string(runes)
}

func generateOps(t *testing.T, r *rand.Rand) []Operation {
	gens := make([]*Document, propertyEditors)
	seen := make([]int, propertyEditors)
	sessions := 0
	newActor := func() string {
		sessions++
		return fmt.Sprintf("session-%03d", sessions)
	}
	for i := range gens {
		gens[i] = NewDocument(newActor())
	}
	var log []Operation
	for len(log) < propertyOps {
		e := r.IntN(propertyEditors)
		if r.Float64() < 0.08 {
			loaded, err := LoadState(newActor(), gens[e].ExportState())
			if err != nil {
				t.Fatal(err)
			}
			gens[e] = loaded
		}
		g := gens[e]
		for seen[e] < len(log) && r.Float64() < 0.7 {
			g.ApplyRemote(log[seen[e]])
			seen[e]++
		}
		visible := len([]rune(g.VisibleText()))
		if visible == 0 || r.Float64() < 0.72 {
			anchor := RootID()
			if offset := r.IntN(visible + 1); offset > 0 {
				anchor, _ = g.ElementAtOffset(offset - 1)
			}
			log = append(log, g.Insert(anchor, randomText(r)))
			continue
		}
		start := r.IntN(visible)
		n := 1 + r.IntN(min(4, visible-start))
		targets := make([]ElementID, 0, n)
		for k := range n {
			id, _ := g.ElementAtOffset(start + k)
			targets = append(targets, id)
		}
		log = append(log, g.Delete(targets))
	}
	return log
}

func shuffledDelivery(r *rand.Rand, log []Operation) []Operation {
	ops := make([]Operation, 0, len(log)+len(log)/8)
	for _, op := range log {
		ops = append(ops, op)
		if p := r.Float64(); p < 0.10 {
			ops = append(ops, op)
		} else if p < 0.13 {
			ops = append(ops, op, op)
		}
	}
	r.Shuffle(len(ops), func(i, j int) { ops[i], ops[j] = ops[j], ops[i] })
	return ops
}

func TestPropertyConvergence(t *testing.T) {
	for _, seed := range propertySeeds {
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 0x9E3779B97F4A7C15))
			log := generateOps(t, r)

			// No two ops share an id or an (actor, lamport) pair, which the
			// sync envelope uses for dedupe.
			ids := map[string]bool{}
			clocks := map[string]bool{}
			for _, op := range log {
				clock := fmt.Sprintf("%s:%d", op.ActorID, op.Lamport)
				if ids[op.ID()] || clocks[clock] {
					t.Fatalf("op %s (lamport %d) reuses an id or clock", op.ID(), op.Lamport)
				}
				ids[op.ID()] = true
				clocks[clock] = true
			}

			replicas := make([]*Document, propertyReplicas)
			for i := range replicas {
				replicas[i] = NewDocument(fmt.Sprintf("replica-%d", i))
				for _, op := range shuffledDelivery(r, log) {
					replicas[i].ApplyRemote(op)
				}
			}
			for i, rep := range replicas {
				if got := rep.PendingCount(); got != 0 {
					t.Errorf("replica %d: pending = %d, want 0", i, got)
				}
				if got, want := rep.VisibleText(), replicas[0].VisibleText(); got != want {
					t.Errorf("replica %d: text = %q, want %q", i, got, want)
				}
				assertSameElements(t, fmt.Sprintf("replica %d", i), rep.Elements(), replicas[0].Elements())
				assertRoundTrip(t, rep, fmt.Sprintf("reloaded-%d", i))
			}

			// Two replicas that each saw part of the ops end up the same as
			// one that saw all of them once one merges the other's state.
			a, b := NewDocument("half-a"), NewDocument("half-b")
			for _, op := range shuffledDelivery(r, log) {
				if r.IntN(2) == 0 {
					a.ApplyRemote(op)
				} else {
					b.ApplyRemote(op)
				}
			}
			if err := a.MergeState(b.ExportState()); err != nil {
				t.Fatal(err)
			}
			if a.PendingCount() != 0 || a.VisibleText() != replicas[0].VisibleText() {
				t.Fatalf("merged text = %q (pending %d), want %q", a.VisibleText(), a.PendingCount(), replicas[0].VisibleText())
			}
			assertSameElements(t, "merged", a.Elements(), replicas[0].Elements())
			if op := a.Insert(RootID(), "x"); op.SequenceStart != 1 || op.Lamport <= replicas[0].Lamport() {
				t.Fatalf("merging changed the counters: %+v", op)
			}
		})
	}
}
