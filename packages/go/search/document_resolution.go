package search

import (
	"strings"
	"unicode"
)

type Document struct {
	ID       string
	Filename string
}

var documentTypes = []struct {
	queryTerms []string
	fileTerms  []string
}{
	{
		queryTerms: []string{"banking", "disclosure"},
		fileTerms:  []string{"banking", "disclosure"},
	},
	{
		queryTerms: []string{"capital", "instrument"},
		fileTerms:  []string{"capital", "instrument"},
	},
	{
		queryTerms: []string{"financial", "report"},
		fileTerms:  []string{"financial", "report"},
	},
}

var monthAliases = map[string]string{
	"jan": "january", "january": "january",
	"feb": "february", "february": "february",
	"mar": "march", "march": "march",
	"apr": "april", "april": "april",
	"may": "may",
	"jun": "june", "june": "june",
	"jul": "july", "july": "july",
	"aug": "august", "august": "august",
	"sep": "september", "sept": "september", "september": "september",
	"oct": "october", "october": "october",
	"nov": "november", "november": "november",
	"dec": "december", "december": "december",
}

func ResolveDocumentIDs(query string, documents []Document) []string {
	queryTerms := normalizedTerms(query)
	var requestedTypes [][]string
	for _, documentType := range documentTypes {
		if containsAll(queryTerms, documentType.queryTerms) {
			requestedTypes = append(requestedTypes, documentType.fileTerms)
		}
	}
	if len(requestedTypes) == 0 {
		return nil
	}

	months := make(map[string]bool)
	years := make(map[string]bool)
	for term := range queryTerms {
		if month, ok := monthAliases[term]; ok {
			months[month] = true
		}
		if len(term) == 4 && term[0] == '2' {
			years[term] = true
		}
	}

	seenFilenames := make(map[string]bool)
	seenIDs := make(map[string]bool)
	var ids []string
	for _, document := range documents {
		if document.ID == "" || document.Filename == "" {
			continue
		}
		filenameKey := strings.ToLower(document.Filename)
		if seenFilenames[filenameKey] {
			continue
		}
		fileTerms := normalizedTerms(document.Filename)

		matchesType := false
		for _, fileType := range requestedTypes {
			if containsAll(fileTerms, fileType) {
				matchesType = true
				break
			}
		}
		if !matchesType {
			continue
		}
		if len(months) > 0 && !intersects(fileTerms, months) {
			continue
		}
		if len(years) > 0 && !intersects(fileTerms, years) {
			continue
		}
		seenFilenames[filenameKey] = true
		if !seenIDs[document.ID] {
			ids = append(ids, document.ID)
			seenIDs[document.ID] = true
		}
	}
	return ids
}

func HasDocumentTypeClue(query string) bool {
	queryTerms := normalizedTerms(query)
	for _, documentType := range documentTypes {
		if containsAll(queryTerms, documentType.queryTerms) {
			return true
		}
	}
	return false
}

func normalizedTerms(text string) map[string]bool {
	terms := make(map[string]bool)
	var term strings.Builder
	flush := func() {
		if term.Len() == 0 {
			return
		}
		value := strings.ToLower(term.String())
		term.Reset()
		switch value {
		case "disclosures":
			value = "disclosure"
		case "instruments":
			value = "instrument"
		case "reports":
			value = "report"
		}
		if month, ok := monthAliases[value]; ok {
			value = month
		}
		terms[value] = true
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			term.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return terms
}

func containsAll(haystack map[string]bool, needles []string) bool {
	for _, needle := range needles {
		if !haystack[needle] {
			return false
		}
	}
	return true
}

func intersects(left, right map[string]bool) bool {
	for value := range left {
		if right[value] {
			return true
		}
	}
	return false
}
