package main

import (
	"reflect"
	"testing"
)

func TestPacketReorderSequenceWrapAndFlush(t *testing.T) {
	var q packetReorder
	var got []string
	emit := func(packet []byte) error { got = append(got, string(packet)); return nil }
	for _, item := range []struct {
		sequence uint16
		packet   string
	}{{65534, "a"}, {0, "c"}, {65535, "b"}, {2, "e"}, {1, "d"}} {
		if err := q.push(item.sequence, []byte(item.packet), emit); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.flush(emit); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c", "d", "e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("packets = %v, want %v", got, want)
	}
}

func TestPacketReorderResumesAfterStreamRestart(t *testing.T) {
	var q packetReorder
	var got []string
	emit := func(packet []byte) error { got = append(got, string(packet)); return nil }
	for _, seq := range []uint16{1000, 1001, 5, 6, 7, 8, 9, 10} {
		if err := q.push(seq, []byte{byte(seq)}, emit); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{string([]byte{232}), string([]byte{233}), string([]byte{9}), string([]byte{10})}; !reflect.DeepEqual(got, want) {
		t.Fatalf("packets after stream restart = %v, want %v", got, want)
	}
}

func TestPacketReorderBoundsLargeDiscontinuity(t *testing.T) {
	var q packetReorder
	var got []string
	emit := func(packet []byte) error { got = append(got, string(packet)); return nil }
	if err := q.push(10, []byte("first"), emit); err != nil {
		t.Fatal(err)
	}
	if err := q.push(1000, []byte("second"), emit); err != nil {
		t.Fatal(err)
	}
	if want := []string{"first", "second"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("large discontinuity emitted %v, want %v", got, want)
	}
	if q.concealed != 0 {
		t.Fatalf("large discontinuity produced %d concealed frames", q.concealed)
	}
}

func FuzzPacketReorderBounded(f *testing.F) {
	f.Add([]byte{0, 1, 0, 3, 0, 2, 255, 255, 0, 0})
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 1024 {
			t.Skip()
		}
		var q packetReorder
		emitted := 0
		emit := func([]byte) error {
			emitted++
			if emitted > maxSequenceGap+reorderWindow+2 {
				t.Fatal("packet processing emitted too many frames")
			}
			return nil
		}
		for i := 0; i+1 < len(input); i += 2 {
			emitted = 0
			sequence := uint16(input[i])<<8 | uint16(input[i+1])
			if err := q.push(sequence, []byte{1}, emit); err != nil {
				t.Fatal(err)
			}
			if len(q.pending) > reorderWindow {
				t.Fatalf("pending packet count is unbounded: %d", len(q.pending))
			}
		}
		emitted = 0
		if err := q.flush(emit); err != nil || len(q.pending) != 0 {
			t.Fatalf("flush left %d packets: %v", len(q.pending), err)
		}
	})
}
