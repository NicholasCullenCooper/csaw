package main

import (
	"strings"
	"testing"
)

func TestPassedOverWarningNamesTheCopyLeftOut(t *testing.T) {
	if got := passedOverWarning(nil); got != "" {
		t.Fatalf("nothing passed over, but it said %q", got)
	}
	one := passedOverWarning([]string{".agents/skills/review/SKILL.md (adopted: .claude/skills/review/SKILL.md)"})
	for _, want := range []string{"1 file is in this project twice", "adopted one copy and left out the other", ".agents/skills/review/SKILL.md (adopted: .claude/skills/review/SKILL.md)"} {
		if !strings.Contains(one, want) {
			t.Errorf("the warning should say %q: %s", want, one)
		}
	}
	two := passedOverWarning([]string{"a (adopted: b)", "c (adopted: d)"})
	if !strings.Contains(two, "2 files are in this project twice") || !strings.Contains(two, "one copy of each") {
		t.Errorf("the warning for two files reads wrong: %s", two)
	}
}
