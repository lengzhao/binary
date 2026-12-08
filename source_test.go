package binary

import (
	"os"
	"testing"
)

func TestSourceFilesAreCanonicalAndIndependent(t *testing.T) {
	files := SourceFiles()
	for _, name := range []string{"encoder.go", "decoder.go", "tags.go", "types.go", "strict.go", "go.mod", "LICENSE"} {
		want, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if files[name] != string(want) {
			t.Fatalf("missing or changed source %s", name)
		}
	}
	if len(files) != 7 {
		t.Fatalf("unexpected bundle: %v", files)
	}
	files["strict.go"] = "mutated"
	if SourceFiles()["strict.go"] == "mutated" {
		t.Fatal("shared mutable source map")
	}
}
