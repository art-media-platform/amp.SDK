package tag_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

func TestGolden(t *testing.T) {
	const dir = "golden"
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fixtures := 0
	for _, file := range files {
		name := file.Name()
		if file.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".out.txt") || !strings.HasSuffix(name, ".txt") {
			continue
		}
		fixtures++
		t.Run(name, func(t *testing.T) {
			checkGolden(t, filepath.Join(dir, name))
		})
	}
	if fixtures == 0 {
		t.Fatal("no input fixtures in", dir)
	}
}

func echoLine(out *bytes.Buffer, line string) {
	billet := tag.Name{}.With(line)
	if billet.ID.IsSet() {
		fmt.Fprintf(out, "%30s   ", "")
		out.WriteString(line)
		out.WriteByte('\n')
		fmt.Fprintf(out, "%30s   %s", billet.ID.Base32(), billet.Canonic())
	}
	out.WriteByte('\n')
}

func checkGolden(t *testing.T, pathIn string) {
	t.Helper()
	input, err := os.ReadFile(pathIn)
	if err != nil {
		t.Fatal(err)
	}
	pathOut := strings.TrimSuffix(pathIn, ".txt") + ".out.txt"
	expected, err := os.ReadFile(pathOut)
	if err != nil {
		t.Fatal(err)
	}

	got := &bytes.Buffer{}
	echoLine(got, ". ✙ בְּרֵאשִׁ֖ית בָּרָ֣א אֱלֹהִ֑ים אֵ֥ת הַשָּׁמַ֖יִם וְאֵ֥ת הָאָֽרֶץ  ✙ .")
	for line := range strings.SplitSeq(string(input), "\n") {
		echoLine(got, line)
	}
	if bytes.Equal(got.Bytes(), expected) {
		return
	}
	want := bytes.NewBuffer(expected)
	for line := 1; ; line++ {
		gotLine, _ := got.ReadString('\n')
		wantLine, _ := want.ReadString('\n')
		if gotLine != wantLine {
			t.Fatalf("%s:%d\n got %q\nwant %q", pathOut, line, gotLine, wantLine)
		}
	}
}
