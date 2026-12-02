package main

// packetReorder holds a small number of packets to absorb ordinary RTP
// reordering. A nil packet passed to emit represents an unrecovered gap.
type packetReorder struct {
	initialized bool
	next        uint16
	pending     map[uint16][]byte
	lateNext    uint16
	lateCount   int
	concealed   uint64
	tooLate     uint64
}

const reorderWindow = 4
const maxSequenceGap = 50

func (q *packetReorder) push(sequence uint16, packet []byte, emit func([]byte) error) error {
	if !q.initialized {
		q.initialized, q.next = true, sequence
	}
	delta := uint16(sequence - q.next)
	if delta >= 1<<15 {
		// A new RTP stream may start with a lower random sequence number.
		// Require several consecutive packets before treating it as a reset.
		if q.lateCount > 0 && sequence == q.lateNext {
			q.lateCount++
		} else {
			q.lateCount = 1
		}
		q.lateNext = sequence + 1
		if q.lateCount < 5 {
			q.tooLate++
			return nil
		}
		if err := q.flush(emit); err != nil {
			return err
		}
		q.next, q.lateCount = sequence, 0
		delta = 0
	} else {
		q.lateCount = 0
	}
	if delta > maxSequenceGap {
		// Do not synthesize an unbounded amount of audio after a long
		// interruption or when a speaker starts a new stream.
		if err := q.flush(emit); err != nil {
			return err
		}
		q.next = sequence
	}
	if q.pending == nil {
		q.pending = make(map[uint16][]byte)
	}
	if _, exists := q.pending[sequence]; exists {
		q.tooLate++
	} else {
		q.pending[sequence] = append([]byte(nil), packet...)
	}
	return q.drain(false, emit)
}

func (q *packetReorder) flush(emit func([]byte) error) error {
	return q.drain(true, emit)
}

func (q *packetReorder) drain(force bool, emit func([]byte) error) error {
	for len(q.pending) > 0 {
		if packet, ok := q.pending[q.next]; ok {
			if err := emit(packet); err != nil {
				return err
			}
			delete(q.pending, q.next)
			q.next++
			continue
		}
		var furthest uint16
		for sequence := range q.pending {
			if distance := uint16(sequence - q.next); distance > furthest {
				furthest = distance
			}
		}
		if !force && furthest < reorderWindow {
			return nil
		}
		if err := emit(nil); err != nil {
			return err
		}
		q.concealed++
		q.next++
	}
	return nil
}
