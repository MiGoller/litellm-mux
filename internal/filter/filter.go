package filter

import (
	"regexp"
	"strings"
)

type FilterMatch struct {
	ColIndex int
	Regex    *regexp.Regexp
	Negate   bool
}

func ParseFilters(filterStrs []string, headers []string) ([]FilterMatch, []string) {
	var filters []FilterMatch
	var rawFilters []string

	for _, fStr := range filterStrs {
		colIdx := -1
		patternStr := fStr

		if strings.Contains(fStr, ":") {
			parts := strings.SplitN(fStr, ":", 2)
			potentialCol := strings.TrimSpace(parts[0])
			if !strings.Contains(potentialCol, " ") && len(potentialCol) <= 15 {
				colSpecLower := strings.ToLower(potentialCol)
				foundIdx := -1
				for idx, h := range headers {
					cleanH := strings.ToLower(h)
					cleanH = strings.NewReplacer(" ", "", "/", "", "$", "", "(", "", ")", "").Replace(cleanH)
					cleanCol := strings.NewReplacer(" ", "", "-", "").Replace(colSpecLower)
					if strings.Contains(cleanH, cleanCol) || strings.HasPrefix(cleanH, cleanCol) {
						foundIdx = idx
						break
					}
				}
				if foundIdx != -1 {
					colIdx = foundIdx
					patternStr = parts[1]
				}
			}
		}

		negate := strings.HasPrefix(patternStr, "!")
		if negate {
			patternStr = patternStr[1:]
		}

		re, err := regexp.Compile("(?i)" + strings.TrimSpace(patternStr))
		if err == nil {
			filters = append(filters, FilterMatch{ColIndex: colIdx, Regex: re, Negate: negate})
		} else {
			rawFilters = append(rawFilters, fStr)
		}
	}

	return filters, rawFilters
}

func EvaluateRow(row []string, filters []FilterMatch) bool {
	for _, f := range filters {
		matched := false
		if f.ColIndex >= 0 && f.ColIndex < len(row) {
			matched = f.Regex.MatchString(row[f.ColIndex])
		} else if f.ColIndex == -1 {
			for _, val := range row {
				if f.Regex.MatchString(val) {
					matched = true
					break
				}
			}
		} else {
			// ColIndex >= 0 but out of row bounds: column found in headers
			// but row is too short → no match (rather than matching all values)
			matched = false
		}
		if f.Negate {
			matched = !matched
		}
		if !matched {
			return false
		}
	}
	return true
}
