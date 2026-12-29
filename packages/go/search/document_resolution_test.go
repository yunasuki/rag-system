package search

import (
	"reflect"
	"testing"
)

func TestResolveDocumentIDsByTypeAndMonth(t *testing.T) {
	documents := []Document{
		{ID: "mar", Filename: "banking-disclosure-statement-mar-2026.pdf"},
		{ID: "june", Filename: "banking-disclosure-statement-june-2026.pdf"},
		{ID: "sep-banking", Filename: "banking-disclosure-statement-sep-2026.pdf"},
		{ID: "sep-capital", Filename: "regulatory-capital-instruments-sep-2026.pdf"},
		{ID: "june-capital", Filename: "regulatory-capital-instruments-june-2026.pdf"},
	}

	for _, test := range []struct {
		name  string
		query string
		want  []string
	}{
		{
			name:  "month alias and one type",
			query: "Retrieve the September 2026 banking disclosure statement",
			want:  []string{"sep-banking"},
		},
		{
			name:  "multiple document types and month",
			query: "Find September 2026 documents covering either banking disclosures or capital instruments",
			want:  []string{"sep-banking", "sep-capital"},
		},
		{
			name:  "both periods for one type",
			query: "Show me regulatory capital instruments from June and September 2026",
			want:  []string{"sep-capital", "june-capital"},
		},
		{
			name:  "content question without document type stays unfiltered",
			query: "What were the risk weighted amounts on 31 March and 31 December 2025?",
			want:  nil,
		},
		{
			name:  "month alone is not a document constraint",
			query: "What changed in September?",
			want:  nil,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := ResolveDocumentIDs(test.query, documents); !reflect.DeepEqual(got, test.want) {
				t.Errorf("ResolveDocumentIDs() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestResolveDocumentIDsUsesLatestDuplicateFilename(t *testing.T) {
	documents := []Document{
		{ID: "new", Filename: "banking-disclosure-statement-sep-2026.pdf"},
		{ID: "old", Filename: "banking-disclosure-statement-sep-2026.pdf"},
	}
	got := ResolveDocumentIDs("September 2026 banking disclosure", documents)
	if !reflect.DeepEqual(got, []string{"new"}) {
		t.Errorf("ResolveDocumentIDs() = %v, want [new]", got)
	}
}

func TestHasDocumentTypeClue(t *testing.T) {
	if !HasDocumentTypeClue("Find the banking disclosure statement for September") {
		t.Fatal("expected document type clue")
	}
	if HasDocumentTypeClue("What was the CET1 ratio in September?") {
		t.Fatal("content question should not trigger filename resolution")
	}
}
