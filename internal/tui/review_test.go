package tui

import "testing"

func TestParseDraft(t *testing.T) {
	d := parseDraft("verdict: changes\n\nLa PR ajoute le backfill.\n\n**Bloquant** : la migration.\n\n## Commentaires\n" +
		"- `apps/api/src/x.ts:42` : null non géré\n  suite du commentaire\n" +
		"- `./core/y.go:7-9` — renommer\n\n## Autre\nfin\n")
	if d.event() != "REQUEST_CHANGES" {
		t.Fatalf("event %q", d.event())
	}
	if len(d.Comments) != 2 {
		t.Fatalf("comments %+v", d.Comments)
	}
	if c := d.Comments[0]; c.Path != "apps/api/src/x.ts" || c.Line != 42 || c.Body != "null non géré\nsuite du commentaire" {
		t.Fatalf("first %+v", c)
	}
	if c := d.Comments[1]; c.Path != "core/y.go" || c.Line != 7 || c.Body != "renommer" {
		t.Fatalf("second %+v", c)
	}
	want := "La PR ajoute le backfill.\n\n**Bloquant** : la migration.\n\n## Autre\nfin"
	if d.Body != want {
		t.Fatalf("body %q", d.Body)
	}
	if parseDraft("verdict: approve\nok").event() != "APPROVE" || parseDraft("rien").event() != "COMMENT" {
		t.Fatal("verdicts")
	}
}

func TestIsReviewWait(t *testing.T) {
	if !isReviewWait("Valider la review") || isReviewWait("Valider le plan") {
		t.Fatal("isReviewWait")
	}
}
