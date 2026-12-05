package rga

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"
)

// A server that lost operations (a restore from backup) and a device that
// has some of them: the operations rebuilt from the device's state give the
// server what both had, and an insert rebuilt is the very operation that
// was made, so storing it again where it is known changes nothing.
func TestMissingOperationsRecoverWhatTheServerLost(t *testing.T) {
	for _, seed := range propertySeeds {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			r := rand.New(rand.NewPCG(seed, 99))
			log := generateOps(t, r)
			device, server, both := NewDocument("device"), NewDocument("server"), NewDocument("both")
			for _, op := range log {
				onDevice, onServer := r.Float64() < 0.8, r.Float64() < 0.5
				if onDevice {
					device.ApplyRemote(op)
				}
				if onServer {
					server.ApplyRemote(op)
				}
				if onDevice || onServer {
					both.ApplyRemote(op)
				}
			}
			ops, err := server.MissingOperations(device.ExportState(), "recovery")
			if err != nil {
				t.Fatal(err)
			}
			made := map[string]Operation{}
			for _, op := range log {
				made[fmt.Sprintf("%s/%d", op.ActorID, op.Lamport)] = op
			}
			seen := map[string]bool{}
			for _, op := range ops {
				k := fmt.Sprintf("%s/%d", op.ActorID, op.Lamport)
				if seen[k] {
					t.Fatalf("two operations with actor and clock %s", k)
				}
				seen[k] = true
				if op.Type != OpInsert {
					continue
				}
				original, ok := made[k]
				if !ok || original.SequenceStart != op.SequenceStart || original.Text != op.Text || anchor(original) != anchor(op) {
					t.Fatalf("rebuilt %+v, made %+v", op, original)
				}
			}
			for _, op := range ops {
				server.ApplyRemote(op)
			}
			got, _ := json.Marshal(server.ExportState())
			want, _ := json.Marshal(both.ExportState())
			if string(got) != string(want) {
				t.Fatalf("recovered state\n%s\nwant\n%s", got, want)
			}
			// Recovering again finds nothing missing.
			if again, _ := server.MissingOperations(device.ExportState(), "recovery-2"); len(again) != 0 {
				t.Fatalf("%d operations missing after recovering", len(again))
			}
		})
	}
}

func anchor(op Operation) ElementID {
	if op.After == nil {
		return RootID()
	}
	return *op.After
}
