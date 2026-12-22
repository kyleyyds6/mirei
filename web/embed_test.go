package web_test

import (
	"bytes"
	"os"
	"testing"

	"mirei/web"
)

func TestEmbeddedAssets(t *testing.T) {
	for _, name := range []string{"index.html", "style.css", "app.js"} {
		t.Run(name, func(t *testing.T) {
			want, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if len(bytes.TrimSpace(want)) == 0 {
				t.Fatalf("%s is empty", name)
			}
			got, err := web.FS.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("embedded %s differs from the source file", name)
			}
		})
	}
}
