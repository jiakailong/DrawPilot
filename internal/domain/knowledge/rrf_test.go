package knowledge

import "testing"

func TestFuseRRFRewardsCandidatesAppearingInBothRankings(t *testing.T) {
	fused := FuseRRF(
		[]Candidate{{ChunkID: "shared", Rank: 1}, {ChunkID: "dense-only", Rank: 1}},
		[]Candidate{{ChunkID: "shared", Rank: 2}, {ChunkID: "lexical-only", Rank: 1}},
		60,
		30,
	)
	if len(fused) != 3 || fused[0].ChunkID != "shared" {
		t.Fatalf("FuseRRF() = %#v, want shared candidate ranked first", fused)
	}
}

func TestScopeRejectsBlankUserOrDuplicateKnowledgeBases(t *testing.T) {
	if _, err := NewScope("", []string{"kb1"}); err == nil {
		t.Fatal("NewScope() accepted a blank user")
	}
	if _, err := NewScope("u1", []string{"kb1", "kb1"}); err == nil {
		t.Fatal("NewScope() accepted duplicate knowledge bases")
	}
}
