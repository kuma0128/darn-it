package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func fixture(t *testing.T, files map[string]string) *tree {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	if err := z.SetComment(strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	for name, s := range files {
		w, err := z.Create("repo-HEAD/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := readZip("test/repo", b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return got
}
func offline(now, prev *tree) *report {
	return (&agent{t: now, old: prev, emit: func(string) {}}).inspect(context.Background())
}

func TestWorkshop(t *testing.T) {
	now, prev := sampleTree("after"), sampleTree("before")
	if stats := prev.audit(); stats.Broken != 0 || stats.Valid != 5 {
		t.Fatalf("before: %+v", stats)
	}
	rep := offline(now, prev)
	if rep.Tally.Checked != 5 || rep.Tally.Broken != 3 || len(rep.Items) != 3 {
		t.Fatalf("scan: %+v", rep)
	}
	if rep.Items[0].Method != "moved" || rep.Items[0].Options[0].Link != "dispatch/preflight.md" {
		t.Fatal(rep.Items[0])
	}
	if rep.Items[2].Method != "ambiguous" || rep.Items[2].Pick != -1 || len(rep.Items[2].Options) != 2 {
		t.Fatal(rep.Items[2])
	}
	if _, _, err := mend(t.Context(), now, rep, []int{0, 88, -1}); !errors.Is(err, errPick) {
		t.Fatal("accepted forged choice")
	}
	one, _, err := mend(t.Context(), now, rep, []int{0, -1, -1})
	if err != nil || one.After.Broken != 2 || !strings.Contains(one.Diff, "+1. Run the [preflight checklist](dispatch/preflight.md)") {
		t.Fatalf("%v %+v", err, one)
	}
	if now.audit().Broken != 3 {
		t.Fatal("mutated source tree")
	}
}

func TestOffsetsAndRoundTrip(t *testing.T) {
	raw := "# Notes\r\n\r\nUse [one](a.md \"title\"), [two](b.md?q=1#hi) and [a][ref].\r\n" +
		"[same reference][ref]\r\n\r\n[ref]: <C file.md> \"a title\"\r\n\r\n`[ignored](bogus.md)`\r\n" +
		"\r\n~~~md\r\n[x](test.md)\r\n~~~\r\n\r\n" + strings.Repeat("spacer\r\n", 10) +
		"![pic](icon.png) and [outside](https://example.org/a)"
	s := fixture(t, map[string]string{
		"月 記.md": raw, "a/a.md": "# A", "b/b.md": "# Hi", "x/C file.md": "# space", "i/icon.png": "x"})
	r := offline(s, nil)
	if r.Tally.Broken != 4 || r.Tally.Skipped != 1 {
		t.Fatalf("stats: %+v", r)
	}
	p, _, err := mend(t.Context(), s, r, []int{0, 0, 0, 0})
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"(a/a.md \"title\")", "(b/b.md?q=1#hi)", "[ref]: <x/C%20file.md>", "(i/icon.png)", "No newline at end of file", "月 記.md"} {
		if !strings.Contains(p.Diff, needle) {
			t.Errorf("missing %s in %s", needle, p.Diff)
		}
	}
	if p.After.Broken != 0 || p.Files != 1 {
		t.Fatal("bad recheck")
	}
}

func TestAnchorsAndScope(t *testing.T) {
	s := fixture(t, map[string]string{
		"README.md": "# Home\n\n[ref](#home) [root](/file.md#intro--email) [again](file.md#intro--email-1)\n\n" +
			"[Japanese](file.md#東京) [manual](file.md#old) [broken](file.md#missing) [x](//outside.example) [mail](mailto:x@a.b) [line](file.txt#L1) [bad](../x.md)\n",
		"file.md": "## Intro & `email`\n\n## Intro & `email`\n\n# 東京\n\n<a name=\"old\"></a>\n", "file.txt": "line one",
	})
	r := s.audit()
	if r.Valid != 5 || r.Checked != 6 || r.Broken != 1 || r.Skipped != 4 {
		t.Fatalf("%+v headings %+v", r, s.docs["file.md"].anchors)
	}
}

func TestHostAndFileBoundaries(t *testing.T) {
	for _, v := range []string{"evil.net///x", "https://notgithub.com/foo/bar", "https://github.com@evil.net/o/r", "owner/..", "../repo", "x/y/../../z", "x/y?user=foo", "a/b#fragment", "file:///etc/passwd", "owner/../../", "user//repo", "x/.git"} {
		if _, err := repoName(v); err == nil {
			t.Errorf("accepted %s", v)
		}
	}
	for _, v := range []string{"a/b", "github.com/a/b", "https://github.com/a/b/", " a/b.git "} {
		if x, err := repoName(v); err != nil || x != "a/b" {
			t.Error(v, x, err)
		}
	}
	for _, v := range []string{"../file.md", "./x", "a//b", "/absolute/b.md", ".gIt/config/file.md", "t\n--- bad.md", "y\\x.md", "t/.. /out.md"} {
		if safeName(v) {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestCaseRootAndCollision(t *testing.T) {
	s := fixture(t, map[string]string{"docs/README.md": "[case](/Images/Logo.PNG) [multiple](a.md) [unknown](never.jpg)\n", "images/logo.png": "png", "a/a.md": "# One\n", "b/a.md": "# Two\n"})
	r := offline(s, nil)
	if r.Items[0].Options[0].Link != "/images/logo.png" || r.Items[1].Pick != -1 || len(r.Items[2].Options) != 0 {
		t.Fatal(r.Items)
	}
	if _, _, err := mend(t.Context(), s, r, []int{0, 1, -1}); err != nil {
		t.Fatal(err)
	}
}
