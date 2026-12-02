package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"layeh.com/gopus"
)

func TestRecorderReordersPacketsAndConcealsGaps(t *testing.T) {
	encoder, err := gopus.NewEncoder(48000, 2, gopus.Audio)
	if err != nil {
		t.Fatal(err)
	}
	packets := make([][]byte, 5)
	for i := range packets {
		pcm := make([]int16, 1920)
		for j := range pcm {
			pcm[j] = int16((i + 1) * 500)
		}
		packets[i], err = encoder.Encode(pcm, 960, 4000)
		if err != nil {
			t.Fatal(err)
		}
	}
	record := func(order []int) []byte {
		t.Helper()
		dir := t.TempDir()
		r := newRecorder(dir)
		if err := r.start(); err != nil {
			t.Fatal(err)
		}
		for _, i := range order {
			if err := r.write("speaker", uint16(100+i), packets[i]); err != nil {
				t.Fatal(err)
			}
		}
		r.stop()
		data, err := os.ReadFile(filepath.Join(dir, "speaker.wav"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	ordered := record([]int{0, 1, 2, 3, 4})
	reordered := record([]int{0, 2, 1, 4, 3})
	if !bytes.Equal(ordered, reordered) {
		t.Fatal("reordered input produced different PCM")
	}
	withGap := record([]int{0, 2, 3, 4})
	if len(withGap) != len(ordered) {
		t.Fatalf("concealed recording has %d bytes, want %d", len(withGap), len(ordered))
	}
}

func TestRecorderWritesFinalizedWAV(t *testing.T) {
	dir := t.TempDir()
	r := newRecorder(dir)
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	encoder, err := gopus.NewEncoder(48000, 2, gopus.Audio)
	if err != nil {
		t.Fatal(err)
	}
	opus, err := encoder.Encode(make([]int16, 1920), 960, 4000)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.write("speaker", 1, opus); err != nil {
		t.Fatal(err)
	}
	r.stop()

	data, err := os.ReadFile(filepath.Join(dir, "speaker.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= 44 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" || string(data[12:16]) != "fmt " {
		t.Fatalf("not a WAV recording: %d bytes", len(data))
	}
	if got, want := binary.LittleEndian.Uint32(data[4:8]), uint32(len(data)-8); got != want {
		t.Fatalf("RIFF size = %d, want %d", got, want)
	}
	if got := binary.LittleEndian.Uint16(data[20:22]); got != 1 {
		t.Fatalf("audio format = %d, want PCM", got)
	}
	if got := binary.LittleEndian.Uint16(data[22:24]); got != 2 {
		t.Fatalf("channels = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 48000 {
		t.Fatalf("sample rate = %d, want 48000", got)
	}
	if got, want := binary.LittleEndian.Uint32(data[40:44]), uint32(len(data)-44); got != want {
		t.Fatalf("data chunk size = %d, want %d", got, want)
	}
}

func TestRecorderDoesNotCreateFilesWhenInactive(t *testing.T) {
	r := newRecorder(t.TempDir())
	if err := r.write("speaker", 1, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if len(r.files) != 0 {
		t.Fatal("inactive recorder created an output file")
	}
}

func TestRecorderFiltersUnselectedSpeakers(t *testing.T) {
	dir := t.TempDir()
	r := newRecorder(dir)
	r.speakerID = "music-bot"
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	defer r.stop()
	if err := r.write("listener", 1, []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("created files for an unselected speaker: %v", entries)
	}
}

func TestPacketStatsCountGapsAcrossSequenceWrap(t *testing.T) {
	r := newRecorder(t.TempDir())
	r.speakerID = "music-bot"
	r.stats = &packetStats{}
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	defer r.stop()
	for _, seq := range []uint16{65534, 65535, 1, 0} {
		r.observePacket("music-bot", seq)
	}
	r.observePacket("listener", 100)
	if r.stats.received != 4 || r.stats.missing != 0 || r.stats.reordered != 1 {
		t.Fatalf("unexpected packet statistics: %+v", r.stats)
	}
}

func TestPacketStatsKeepUnrecoveredGapsAndBoundHistory(t *testing.T) {
	r := newRecorder(t.TempDir())
	r.stats = &packetStats{}
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	defer r.stop()
	r.observePacket("speaker", 1)
	r.observePacket("speaker", 401)
	if r.stats.missing != 399 || len(r.stats.pendingMissing) != 256 {
		t.Fatalf("unexpected gap tracking: %+v", r.stats)
	}
	r.observePacket("speaker", 400)
	if r.stats.missing != 398 || r.stats.reordered != 1 {
		t.Fatalf("late packet did not repair the gap: %+v", r.stats)
	}
	r.observePacket("speaker", 400)
	if r.stats.missing != 398 {
		t.Fatalf("duplicate packet repaired a gap twice: %+v", r.stats)
	}
}
