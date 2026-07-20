package knowledge

import (
	"sort"
	"strings"
)

// FuseRRF merges independently ranked dense and lexical candidates with
// reciprocal-rank fusion. A candidate present in both inputs receives both
// contributions, which avoids choosing a source-specific false positive.
func FuseRRF(dense, lexical []Candidate, constant, limit int) []Candidate {
	if constant < 1 {
		constant = 60
	}
	merged := make(map[string]Candidate, len(dense)+len(lexical))
	add := func(candidates []Candidate) {
		for index, candidate := range candidates {
			id := strings.TrimSpace(candidate.ChunkID)
			if id == "" {
				continue
			}
			rank := candidate.Rank
			if rank < 1 {
				rank = index + 1
			}
			current, exists := merged[id]
			if !exists {
				candidate.ChunkID = id
				candidate.Rank = rank
				candidate.Score = 0
				current = candidate
			}
			current.Score += 1 / float64(constant+rank)
			merged[id] = current
		}
	}
	add(dense)
	add(lexical)
	result := make([]Candidate, 0, len(merged))
	for _, candidate := range merged {
		result = append(result, candidate)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Score == result[j].Score {
			return result[i].ChunkID < result[j].ChunkID
		}
		return result[i].Score > result[j].Score
	})
	if limit > 0 && len(result) > limit {
		return result[:limit]
	}
	return result
}
