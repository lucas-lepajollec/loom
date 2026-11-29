package llamacpp

import (
	"slices"
	"testing"
)

func TestDropMTPDraftRemovesOnlyMTPDrafting(t *testing.T) {
	args := []string{"bin", "-m", "x.gguf", "--flash-attn", "on", "--spec-type", "draft-mtp", "--spec-draft-n-min", "0", "--spec-draft-n-max=3", "--jinja"}
	got, dropped := dropMTPDraft(args)
	if !dropped || !slices.Equal(got, []string{"bin", "-m", "x.gguf", "--flash-attn", "on", "--jinja"}) {
		t.Fatalf("%v %v", dropped, got)
	}
	keep := []string{"bin", "--spec-type", "ngram", "--spec-draft-n-max", "8"}
	if got, dropped := dropMTPDraft(keep); dropped || !slices.Equal(got, keep) {
		t.Fatalf("n-gram drafting must stay: %v", got)
	}
}
