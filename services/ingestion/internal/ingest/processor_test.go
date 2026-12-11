package ingest

import (
	"strings"
	"testing"

	"github.com/yunasuki/rag-system/packages/go/search"
)

func TestChunkTextBoundsAndOverlap(t *testing.T) {
	input := strings.Repeat("alpha beta gamma delta ", 20)
	chunks := chunkText(input, 40, 8)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for i, chunk := range chunks {
		if got := len([]rune(chunk)); got > 40 {
			t.Errorf("chunk %d has %d runes; maximum is 40", i, got)
		}
		if strings.TrimSpace(chunk) != chunk {
			t.Errorf("chunk %d has surrounding whitespace", i)
		}
	}
	if !strings.Contains(chunks[1], strings.TrimSpace(chunks[0][len(chunks[0])-8:])) {
		t.Fatal("expected adjacent chunks to retain their overlap")
	}
}

func TestChunkTextPreservesUnicode(t *testing.T) {
	input := strings.Repeat("你好，世界。", 20)
	chunks := chunkText(input, 25, 5)
	if len(chunks) < 2 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for _, chunk := range chunks {
		if !strings.Contains(chunk, "你好") {
			t.Errorf("chunk %q lost Unicode text", chunk)
		}
	}
}

func TestSparseTermsAreSortedAndCountRepeatedWords(t *testing.T) {
	first := search.SparseTerms("RAG rag retrieval")
	second := search.SparseTerms("RAG rag retrieval")
	if len(first.Indices) != 2 || len(first.Values) != 2 {
		t.Fatalf("expected 2 unique terms, got indices=%v values=%v", first.Indices, first.Values)
	}
	if first.Indices[0] >= first.Indices[1] {
		t.Fatalf("term indices are not sorted: %v", first.Indices)
	}
	if first.Indices[0] != second.Indices[0] || first.Indices[1] != second.Indices[1] {
		t.Fatal("term indices are not deterministic")
	}
	if first.Values[0] != second.Values[0] || first.Values[1] != second.Values[1] {
		t.Fatal("term weights are not deterministic")
	}
	if first.Values[0] != float32(1+0.6931471805599453) {
		t.Fatalf("repeated term should receive logarithmic term frequency, got %v", first.Values)
	}
}

func TestPointIDIsDeterministicUUID(t *testing.T) {
	first := pointID("c253d18d-fca7-4e31-b50d-9c2a61e97c31", 2)
	if first != pointID("c253d18d-fca7-4e31-b50d-9c2a61e97c31", 2) {
		t.Fatal("point ID changed for identical document and chunk")
	}
	if len(first) != 36 || first[14] != '5' {
		t.Fatalf("point ID is not a version 5 UUID: %q", first)
	}
	if first == pointID("c253d18d-fca7-4e31-b50d-9c2a61e97c31", 3) {
		t.Fatal("different chunks received the same point ID")
	}
}
