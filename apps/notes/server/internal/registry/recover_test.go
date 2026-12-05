package registry

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

// A server that lost operations and a device that has some of them: the
// operations rebuilt from the device's state give the server what both had.
func TestMissingOperationsRecoverWhatTheServerLost(t *testing.T) {
	for seed := range uint64(20) {
		t.Run(fmt.Sprint("seed-", seed), func(t *testing.T) {
			rnd := rand.New(rand.NewPCG(seed, 11))
			writers := []*Registry{New("w1"), New("w2")}
			var log []Operation
			for range 80 {
				w := writers[rnd.IntN(2)]
				for _, op := range log {
					if rnd.Float64() < 0.2 {
						w.Apply(op)
					}
				}
				id := fmt.Sprintf("n%d", rnd.IntN(5))
				switch rnd.IntN(4) {
				case 0:
					log = append(log, w.Create(id, Metadata{CreatedAt: fmt.Sprint(rnd.IntN(3)), Source: "typed"}))
				case 1:
					var date *string
					if rnd.Float64() < 0.7 {
						d := fmt.Sprint("2026-0", 1+rnd.IntN(9))
						date = &d
					}
					log = append(log, w.SetNoteDate(id, date))
				case 2:
					log = append(log, w.SetFiled(id, rnd.IntN(2) == 0))
				default:
					log = append(log, w.SetTrashed(id, rnd.IntN(2) == 0))
				}
			}
			device, server, both := New("device"), New("server"), New("both")
			for _, op := range log {
				onDevice, onServer := rnd.Float64() < 0.8, rnd.Float64() < 0.5
				if onDevice {
					device.Apply(op)
				}
				if onServer {
					server.Apply(op)
				}
				if onDevice || onServer {
					both.Apply(op)
				}
			}
			ops, err := server.MissingOperations(device.ExportState())
			if err != nil {
				t.Fatal(err)
			}
			for _, op := range ops {
				server.Apply(op)
			}
			if got, want := mustJSON(t, server.ExportState()), mustJSON(t, both.ExportState()); got != want {
				t.Fatalf("recovered\n%s\nwant\n%s", got, want)
			}
			if again, _ := server.MissingOperations(device.ExportState()); len(again) != 0 {
				t.Fatalf("%d operations missing after recovering", len(again))
			}
		})
	}
}
