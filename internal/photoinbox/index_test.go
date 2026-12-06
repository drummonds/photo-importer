package photoinbox

import (
	"context"
	"testing"
)

func TestIndexTakesEvery40DigitHexWordAsASHA1(t *testing.T) {
	in := Inbox{Path: t.TempDir()}
	out := `File Name;Mime Type;Size;Checksum
1990/a.jpg;image/jpeg;6.5 MB;783b9871cb07a5417e0e88f43fae25a1ce4abfab
1990/deadbeef.jpg;image/jpeg;6.2 MB;B7EDF92F5A4D2880798AE87B86CA3A8AFE835B42
not-a-hash;783b9871cb07a5417e0e88f43fae25a1ce4abfab00
`
	idx, err := in.Index(context.Background(), "cat <<'EOF'\n"+out+"EOF")
	if err != nil {
		t.Fatal(err)
	}
	if len(idx) != 2 || !idx.Has("783b9871cb07a5417e0e88f43fae25a1ce4abfab") || !idx.Has("b7edf92f5a4d2880798ae87b86ca3a8afe835b42") {
		t.Errorf("index = %v, want the two hashes, lower case", idx)
	}
}

func TestIndexWithNoHashesIsAnError(t *testing.T) {
	if _, err := (Inbox{Path: t.TempDir()}).Index(context.Background(), "echo nothing here"); err == nil {
		t.Error("want an error when the index command prints no hash")
	}
}

func TestIndexCommandFailureIsAnError(t *testing.T) {
	if _, err := (Inbox{Path: t.TempDir()}).Index(context.Background(), "echo 783b9871cb07a5417e0e88f43fae25a1ce4abfab; exit 1"); err == nil {
		t.Error("want an error when the index command fails")
	}
}

func TestIndexKnowsTheLibraryPathOfEachHash(t *testing.T) {
	in := Inbox{Path: t.TempDir()}
	out := `File Name;Mime Type;Size;Checksum
1990/a; b.jpg;image/jpeg;6.5 MB;783b9871cb07a5417e0e88f43fae25a1ce4abfab
B7EDF92F5A4D2880798AE87B86CA3A8AFE835B42
`
	idx, err := in.Index(context.Background(), "cat <<'EOF'\n"+out+"EOF")
	if err != nil {
		t.Fatal(err)
	}
	if got := idx.Path("783b9871cb07a5417e0e88f43fae25a1ce4abfab"); got != "1990/a; b.jpg" {
		t.Errorf("Path = %q", got)
	}
	// A hash listed with no file name is indexed, at an unknown path.
	if !idx.Has("b7edf92f5a4d2880798ae87b86ca3a8afe835b42") || idx.Path("b7edf92f5a4d2880798ae87b86ca3a8afe835b42") != "" {
		t.Error("bare hash: want indexed with no path")
	}
}
