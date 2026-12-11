package search

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"unicode"
)

type SparseVector struct {
	Indices []uint32  `json:"indices"`
	Values  []float32 `json:"values"`
}

func SparseTerms(text string) SparseVector {
	counts := tokenCounts(text)
	return makeSparseVector(counts, true)
}

func SparseQuery(text string) SparseVector {
	counts := tokenCounts(text)
	for token := range counts {
		counts[token] = 1
	}
	return makeSparseVector(counts, false)
}

func tokenCounts(text string) map[string]int {
	counts := make(map[string]int)
	var term strings.Builder
	flush := func() {
		if term.Len() == 0 {
			return
		}
		counts[strings.ToLower(term.String())]++
		term.Reset()
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			term.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return counts
}

func makeSparseVector(counts map[string]int, logarithmicFrequency bool) SparseVector {
	indices := make([]uint32, 0, len(counts))
	termByIndex := make(map[uint32]string, len(counts))
	for term := range counts {
		hash := sha256.Sum256([]byte(term))
		index := binary.BigEndian.Uint32(hash[:4]) & 0x7fffffff
		if previous, ok := termByIndex[index]; ok && previous != term {
			continue
		}
		termByIndex[index] = term
		indices = append(indices, index)
	}
	sort.Slice(indices, func(i, j int) bool { return indices[i] < indices[j] })

	values := make([]float32, len(indices))
	for i, index := range indices {
		count := counts[termByIndex[index]]
		values[i] = 1
		if logarithmicFrequency {
			values[i] = float32(1 + math.Log(float64(count)))
		}
	}
	return SparseVector{Indices: indices, Values: values}
}
