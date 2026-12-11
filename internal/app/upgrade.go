package app

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	t10deploy "t10-deploy"
	"t10-deploy/internal/release"
)

// UpgradeOptions are upgrade's flags.
type UpgradeOptions struct {
	Options
	To    string // the release to move to; default the newest this tool knows
	Apply bool   // change the config's release: and start it
}

// Upgrade previews moving a config to another release: which images change, and
// what else differs in the rendered output. With Apply it then edits only the
// release: line (and release_digest, if there is one) and runs up.
func Upgrade(stdout, stderr io.Writer, u UpgradeOptions) error {
	cur, err := Load(u.Options)
	if err != nil {
		return err
	}
	to := u.To
	if to == "" {
		rels := u.Releases
		if rels == nil {
			rels = t10deploy.Releases()
		}
		names := release.List(rels)
		if len(names) == 0 {
			return fmt.Errorf("no release to move to")
		}
		to = names[len(names)-1]
	}
	if to == cur.Release.Name {
		fmt.Fprintf(stdout, "already on %s\n", to)
		return nil
	}
	next := u.Options
	next.Release = to
	np, err := Load(next)
	if err != nil {
		return err
	}
	if !np.OK() {
		Print(stdout, np)
		return ExitError(1)
	}

	fmt.Fprintf(stdout, "%s -> %s\n\nImages:\n", cur.Release.Name, to)
	n := 0
	for _, name := range SortedKeys(np.Release.Images) {
		if !np.ImageUsed(name) {
			continue
		}
		old, had := cur.Release.Images[name]
		switch {
		case !had:
			fmt.Fprintf(stdout, "  + %s %s\n", name, np.Release.Images[name])
			n++
		case old != np.Release.Images[name]:
			fmt.Fprintf(stdout, "  ~ %s\n      %s\n   -> %s\n", name, old, np.Release.Images[name])
			n++
		}
	}
	if n == 0 {
		fmt.Fprintln(stdout, "  none change")
	}

	diff, err := renderedDiff(u.Options, next)
	if err != nil {
		return err
	}
	if diff != "" {
		fmt.Fprintf(stdout, "\nOther differences in what would be written:\n%s", diff)
	}
	if !u.Apply {
		fmt.Fprintf(stdout, "\nNothing was changed. To apply: t10-deploy upgrade --to %s --apply\n", to)
		return nil
	}
	if err := setRelease(cur.Config.Path, to, np.Release.Digest, cur.Config.ReleaseDigest != ""); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\n%s now says release: %s\n", filepath.Base(cur.Config.Path), to)
	return Up(stdout, stderr, u.Options)
}

var (
	releaseLine = regexp.MustCompile(`(?m)^(release:[ \t]*)\S+`)
	digestLine  = regexp.MustCompile(`(?m)^(release_digest:[ \t]*)\S+`)
)

// setRelease edits the release: line (and release_digest:) in place, keeping everything else.
func setRelease(path, to, digest string, hasDigest bool) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !releaseLine.Match(data) {
		return fmt.Errorf("%s: no top-level release: line to change", path)
	}
	data = releaseLine.ReplaceAll(data, []byte("${1}"+to))
	if hasDigest {
		if !digestLine.Match(data) {
			return fmt.Errorf("%s: release_digest isn't a plain top-level line; change it by hand to %s", path, digest)
		}
		data = digestLine.ReplaceAll(data, []byte("${1}"+digest))
	}
	return os.WriteFile(path, data, 0o644)
}

// renderedDiff renders the config at its release and at the next into temporary
// folders, sharing one copy of the state so generated secrets match, and diffs the files.
func renderedDiff(cur, next Options) (string, error) {
	tmp, err := os.MkdirTemp("", "t10-upgrade-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	state := cur.State
	if state == "" {
		c, err := Load(cur)
		if err != nil {
			return "", err
		}
		home, _ := os.UserHomeDir()
		state = filepath.Join(home, ".t10", c.Config.Name)
	}
	var dirs [2]string
	for i, o := range []Options{cur, next} {
		o.Out = filepath.Join(tmp, fmt.Sprint(i), "out")
		o.State = filepath.Join(tmp, fmt.Sprint(i), "state")
		if err := copyTree(state, o.State); err != nil {
			return "", err
		}
		if _, err := Render(io.Discard, o); err != nil {
			return "", err
		}
		dirs[i] = o.Out
	}
	return diffTrees(dirs[0], dirs[1])
}

func copyTree(from, to string) error {
	if _, err := os.Stat(from); err != nil {
		return os.MkdirAll(to, 0o700)
	}
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o700)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o600)
	})
}

// diffTrees lists each file that differs, with its changed lines.
func diffTrees(a, b string) (string, error) {
	files := map[string]bool{}
	for _, root := range []string{a, b} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, p)
				files[rel] = true
			}
			return nil
		})
	}
	var out strings.Builder
	for _, rel := range SortedKeys(files) {
		x, _ := os.ReadFile(filepath.Join(a, rel))
		y, _ := os.ReadFile(filepath.Join(b, rel))
		if string(x) == string(y) {
			continue
		}
		fmt.Fprintf(&out, "  %s\n", rel)
		for _, l := range lineDiff(strings.Split(string(x), "\n"), strings.Split(string(y), "\n")) {
			fmt.Fprintf(&out, "    %s\n", l)
		}
	}
	return out.String(), nil
}

// lineDiff is the lines only in a, marked "-", and only in b, marked "+", by
// longest common subsequence.
func lineDiff(a, b []string) []string {
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, "- "+a[i])
	}
	for ; j < m; j++ {
		out = append(out, "+ "+b[j])
	}
	return out
}
