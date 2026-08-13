package upload

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
)

func TestCreateUploadComplete(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	chunkSize := int64(1 << 20) // 1 MiB
	totalSize := int64(2500000)
	sess, err := s.Create(context.Background(), "b", "dir/file.bin", totalSize, chunkSize, "application/octet-stream", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if sess.TotalChunks != 3 {
		t.Fatalf("want 3 chunks, got %d", sess.TotalChunks)
	}
	data := make([]byte, totalSize)
	for i := range data {
		data[i] = byte(i % 251)
	}
	for i := 0; i < sess.TotalChunks; i++ {
		start := int64(i) * chunkSize
		end := start + chunkSize
		if end > totalSize {
			end = totalSize
		}
		if _, err := s.UploadChunk(context.Background(), sess.ID, i, bytes.NewReader(data[start:end])); err != nil {
			t.Fatalf("chunk %d: %v", i, err)
		}
	}
	got, err := s.Get(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Missing()) != 0 {
		t.Fatalf("want no missing chunks, got %v", got.Missing())
	}
	reader, size, err := s.Complete(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if size != totalSize {
		t.Fatalf("want size %d, got %d", totalSize, size)
	}
	assembled, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(assembled, data) {
		t.Fatal("assembled content does not match")
	}
}

func TestResumeAfterInterruption(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	chunkSize := int64(1 << 20)
	totalSize := int64(chunkSize * 3)
	sess, err := s.Create(context.Background(), "b", "k", totalSize, chunkSize, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte{0xAB}, int(chunkSize))
	if _, err := s.UploadChunk(context.Background(), sess.ID, 0, bytes.NewReader(chunk)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadChunk(context.Background(), sess.ID, 2, bytes.NewReader(chunk)); err != nil {
		t.Fatal(err)
	}
	// Simulate a client that lost its connection: it asks the session
	// which chunks are still missing and uploads only those.
	got, err := s.Get(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if missing := got.Missing(); len(missing) != 1 || missing[0] != 1 {
		t.Fatalf("want only chunk 1 missing, got %v", missing)
	}
	if _, err := s.UploadChunk(context.Background(), sess.ID, 1, bytes.NewReader(chunk)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Complete(sess.ID); err != nil {
		t.Fatalf("complete after resume: %v", err)
	}
}

func TestCompleteRequiresAllChunks(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Create(context.Background(), "b", "k", 3<<20, 1<<20, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadChunk(context.Background(), sess.ID, 0, bytes.NewReader(bytes.Repeat([]byte{1}, 1<<20))); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Complete(sess.ID); !errors.Is(err, ErrNotComplete) {
		t.Fatalf("want ErrNotComplete, got %v", err)
	}
}

func TestChunkTooBigAndOutOfRange(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Create(context.Background(), "b", "k", 100, 1<<20, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadChunk(context.Background(), sess.ID, 5, bytes.NewReader(make([]byte, 10))); err == nil {
		t.Fatal("want out-of-range error")
	}
	big := bytes.Repeat([]byte{1}, (1<<20)+1)
	if _, err := s.UploadChunk(context.Background(), sess.ID, 0, bytes.NewReader(big)); err == nil {
		t.Fatal("want chunk-too-big error")
	}
}

func TestRecoverFromDisk(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := s.Create(context.Background(), "b", "k", 2<<20, 1<<20, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadChunk(context.Background(), sess.ID, 0, bytes.NewReader(bytes.Repeat([]byte{7}, 1<<20))); err != nil {
		t.Fatal(err)
	}
	// A new store over the same directory simulates a gateway restart.
	s2, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get(sess.ID)
	if err != nil {
		t.Fatalf("session lost after restart: %v", err)
	}
	if len(got.Uploaded) != 1 || got.Uploaded[0].Index != 0 {
		t.Fatalf("want uploaded chunk 0, got %+v", got.Uploaded)
	}
	if err := s2.Delete(sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Get(sess.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
}

func TestSessionIDResume(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Create(context.Background(), "b", "k", 5<<20, 1<<20, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != first.ID {
		t.Fatalf("want same session id, got %s", got.ID)
	}
}
