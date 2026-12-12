package prompt

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// keyInput returns each part in one read, as a terminal returns each key in one read, and
// then the end of the input.
type keyInput struct{ parts []string }

func (k *keyInput) Read(p []byte) (int, error) {
	if len(k.parts) == 0 {
		return 0, io.EOF
	}
	n := copy(p, k.parts[0])
	if n < len(k.parts[0]) {
		k.parts[0] = k.parts[0][n:]
	} else {
		k.parts = k.parts[1:]
	}
	return n, nil
}

func fake(parts ...string) (*Terminal, *bytes.Buffer) {
	out := &bytes.Buffer{}
	return &Terminal{In: &keyInput{parts: parts}, Out: out}, out
}

const (
	up    = "\x1b[A"
	down  = "\x1b[B"
	right = "\x1b[C"
	left  = "\x1b[D"
)

func TestDecode(t *testing.T) {
	cases := []struct {
		in   string
		kind keyKind
		n    int
		more bool
	}{
		{"\r", keyEnter, 1, false},
		{"\n", keyEnter, 1, false},
		{"\x03", keyCancel, 1, false},
		{"\x04", keyCancel, 1, false},
		{"\x1b", keyCancel, 1, false},
		{"\x1b\x1b", keyCancel, 1, false},
		{"\x7f", keyBackspace, 1, false},
		{"\x08", keyBackspace, 1, false},
		{"\x15", keyClear, 1, false},
		{"\x01", keyHome, 1, false},
		{"\x05", keyEnd, 1, false},
		{"\t", keyNone, 1, false},
		{up, keyUp, 3, false},
		{down, keyDown, 3, false},
		{right, keyRight, 3, false},
		{left, keyLeft, 3, false},
		{"\x1bOA", keyUp, 3, false},
		{"\x1b[H", keyHome, 3, false},
		{"\x1b[F", keyEnd, 3, false},
		{"\x1b[1~", keyHome, 4, false},
		{"\x1b[7~", keyHome, 4, false},
		{"\x1b[4~", keyEnd, 4, false},
		{"\x1b[3~", keyDelete, 4, false},
		{"\x1b[5~", keyPageUp, 4, false},
		{"\x1b[6~", keyPageDown, 4, false},
		{"\x1b[1;5C", keyRight, 6, false},
		{"\x1b[200~", keyNone, 6, false},
		{"\x1bx", keyNone, 2, false},
		{"\x1b[", keyNone, 0, true},
		{"\x1b[1;5", keyNone, 0, true},
		{"\x1bO", keyNone, 0, true},
		{"a", keyRune, 1, false},
		{"ä", keyRune, 2, false},
		{"\xc3", keyNone, 0, true},
		{"\xc2\x85", keyNone, 2, false}, // a control character in UTF-8
	}
	for _, c := range cases {
		k, n, more := decode([]byte(c.in))
		if more != c.more || (!more && (k.kind != c.kind || n != c.n)) {
			t.Errorf("decode(%q) = %v, %d, %v; want %v, %d, %v", c.in, k.kind, n, more, c.kind, c.n, c.more)
		}
	}
}

func TestInput(t *testing.T) {
	cases := []struct {
		name  string
		def   string
		parts []string
		want  string
	}{
		{"default", "main", []string{"\r"}, "main"},
		{"typed", "", []string{"a", "b", "\r"}, "ab"},
		{"trimmed", "", []string{"  a b  ", "\r"}, "a b"},
		{"insert in the middle", "abc", []string{left, left, "X", "\r"}, "aXbc"},
		{"clear", "abc", []string{"\x15", "x", "y", "\r"}, "xy"},
		{"backspace and delete", "abc", []string{"\x7f", "\x01", "\x1b[3~", "\r"}, "b"},
		{"home and end", "bc", []string{"\x1b[H", "a", "\x1b[F", "d", "\r"}, "abcd"},
		{"carriage return and line feed", "", []string{"x\r\n"}, "x"},
	}
	for _, c := range cases {
		term, out := fake(c.parts...)
		got, err := term.Input("Name:", c.def, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: Input = %q, %v; want %q", c.name, got, err, c.want)
		}
		if !strings.HasSuffix(out.String(), "? Name: "+c.want+"\r\n") {
			t.Errorf("%s: the answer line is missing: %q", c.name, out.String())
		}
	}
}

func TestInputValidate(t *testing.T) {
	notEmpty := func(v string) error {
		if v == "" {
			return errors.New("a value is needed")
		}
		return nil
	}
	term, out := fake("\r\n", "a", "\r")
	got, err := term.Input("Name:", "", notEmpty)
	if err != nil || got != "a" {
		t.Fatalf("Input = %q, %v; want a", got, err)
	}
	// The line feed after the carriage return is not a second Enter, so the error shows once.
	if n := strings.Count(out.String(), "✗ a value is needed"); n != 1 {
		t.Errorf("the error shows %d times, want 1: %q", n, out.String())
	}
}

func TestCancel(t *testing.T) {
	for _, in := range []string{"\x1b", "\x03", "\x04", ""} {
		var parts []string
		if in != "" {
			parts = []string{"abc", in}
		}
		term, out := fake(parts...)
		if _, err := term.Input("Name:", "def", nil); !errors.Is(err, ErrCancelled) {
			t.Errorf("Input with %q: %v; want ErrCancelled", in, err)
		}
		if !strings.HasSuffix(out.String(), "? Name: (cancelled)\r\n") {
			t.Errorf("Input with %q: the cancel line is missing: %q", in, out.String())
		}
		term, _ = fake(in)
		if _, err := term.Select(List{Message: "Pick:", Options: []string{"a"}}); !errors.Is(err, ErrCancelled) {
			t.Errorf("Select with %q: %v; want ErrCancelled", in, err)
		}
		term, _ = fake(in)
		if v, err := term.Confirm("Sure?", true); !errors.Is(err, ErrCancelled) || v {
			t.Errorf("Confirm with %q: %v, %v; want false, ErrCancelled", in, v, err)
		}
	}
}

func TestReadError(t *testing.T) {
	failure := errors.New("broken")
	term := &Terminal{In: io.MultiReader(strings.NewReader("a"), &failingReader{failure}), Out: io.Discard}
	if _, err := term.Input("Name:", "", nil); !errors.Is(err, failure) {
		t.Errorf("Input = %v; want the read error", err)
	}
}

type failingReader struct{ err error }

func (f *failingReader) Read([]byte) (int, error) { return 0, f.err }

func TestSecret(t *testing.T) {
	term, out := fake("s3cret ", "\r")
	got, err := term.Secret("Token:", nil)
	if err != nil || got != "s3cret " {
		t.Fatalf("Secret = %q, %v; want the text as typed", got, err)
	}
	if strings.Contains(out.String(), "s3cret") {
		t.Errorf("the screen shows the secret: %q", out.String())
	}
	if !strings.Contains(out.String(), "*******") || !strings.HasSuffix(out.String(), "? Token:\r\n") {
		t.Errorf("the screen does not show the stars and the question: %q", out.String())
	}
}

func TestConfirm(t *testing.T) {
	cases := []struct {
		def   bool
		parts []string
		want  bool
		line  string
	}{
		{true, []string{"\r"}, true, "Yes"},
		{false, []string{"\r"}, false, "No"},
		{true, []string{"n", "\r"}, false, "No"},
		{false, []string{"J", "a", "\r"}, true, "Yes"},
		{false, []string{"x", "\r", "\x15", "yes", "\r"}, true, "Yes"},
	}
	for _, c := range cases {
		term, out := fake(c.parts...)
		got, err := term.Confirm("Sure?", c.def)
		if err != nil || got != c.want {
			t.Errorf("Confirm(%v) with %q = %v, %v; want %v", c.def, c.parts, got, err, c.want)
		}
		if !strings.HasSuffix(out.String(), "? Sure? "+c.line+"\r\n") {
			t.Errorf("Confirm(%v) with %q: the answer line is missing: %q", c.def, c.parts, out.String())
		}
	}
	term, out := fake("x", "\r", "\x7f", "y", "\r")
	if _, err := term.Confirm("Sure?", false); err != nil || !strings.Contains(out.String(), errYesNo.Error()) {
		t.Errorf("Confirm with x: %v, the error is missing: %q", err, out.String())
	}
}

func TestSelect(t *testing.T) {
	l := List{Message: "Pick:", Options: []string{"alpha", "beta", "gamma"}, Notes: []string{"first", "second", "third"}}
	cases := []struct {
		name    string
		def     []int
		parts   []string
		want    int
		problem string
	}{
		{"first", nil, []string{"\r"}, 0, ""},
		{"down", nil, []string{down, "\r"}, 1, ""},
		{"wrap up", nil, []string{up, "\r"}, 2, ""},
		{"wrap down", nil, []string{down, down, down, "\r"}, 0, ""},
		{"default", []int{2}, []string{"\r"}, 2, ""},
		{"end and home", nil, []string{"\x1b[F", "\r"}, 2, ""},
		{"filter on the label", nil, []string{"G", "A", "\r"}, 2, ""},
		{"filter on the note", nil, []string{"s", "e", "c", "\r"}, 1, ""},
		{"no match then backspace", nil, []string{"z", "\r", "\x7f", down, "\r"}, 1, "no option matches the filter"},
		{"cursor stays on its option", nil, []string{down, down, "a", "\r"}, 2, ""},
	}
	for _, c := range cases {
		l.Default = c.def
		term, out := fake(c.parts...)
		got, err := term.Select(l)
		if err != nil || got != c.want {
			t.Errorf("%s: Select = %d, %v; want %d", c.name, got, err, c.want)
		}
		if !strings.HasSuffix(out.String(), "? Pick: "+l.Options[c.want]+"\r\n") {
			t.Errorf("%s: the answer line is missing: %q", c.name, out.String())
		}
		if c.problem != "" && !strings.Contains(out.String(), c.problem) {
			t.Errorf("%s: the problem %q is missing: %q", c.name, c.problem, out.String())
		}
	}
}

func TestSelectNotes(t *testing.T) {
	term, out := fake("\r")
	if _, err := term.Select(List{Message: "Pick:", Options: []string{"a", "long"}, Notes: []string{"one", "two"}}); err != nil {
		t.Fatal(err)
	}
	// The notes stand in one column, two spaces after the longest option.
	if !strings.Contains(out.String(), "> a     one") || !strings.Contains(out.String(), "  long  two") {
		t.Errorf("the notes are not in one column: %q", out.String())
	}
}

func TestSelectPages(t *testing.T) {
	options := make([]string, 30)
	for i := range options {
		options[i] = string(rune('a'+i%26)) + string(rune('0'+i/26))
	}
	term, out := fake("\x1b[6~", "\x1b[6~", "\r")
	got, err := term.Select(List{Message: "Pick:", Options: options, PageSize: 10})
	if err != nil || got != 20 {
		t.Fatalf("Select = %d, %v; want 20", got, err)
	}
	// Page Down moves the cursor by one page, and the page follows the cursor.
	if !strings.Contains(out.String(), "1 to 10 of 30") || !strings.Contains(out.String(), "12 to 21 of 30") {
		t.Errorf("the place of the page is missing: %q", out.String())
	}
}

func TestMultiSelect(t *testing.T) {
	l := List{Message: "Tools:", Options: []string{"go", "git", "task"}}
	cases := []struct {
		name  string
		def   []int
		min   int
		parts []string
		want  []int
	}{
		{"nothing", nil, 0, []string{"\r"}, []int{}},
		{"space", nil, 0, []string{" ", down, " ", "\r"}, []int{0, 1}},
		{"uncheck a default", []int{0, 2}, 0, []string{" ", "\r"}, []int{2}},
		{"all", nil, 0, []string{right, "\r"}, []int{0, 1, 2}},
		{"none", []int{0, 1}, 0, []string{left, "\r"}, []int{}},
		{"all shown", nil, 0, []string{"g", right, "\x15", "\r"}, []int{0, 1}},
		{"min", nil, 1, []string{"\r", down, down, " ", "\r"}, []int{2}},
	}
	for _, c := range cases {
		l.Default, l.Min = c.def, c.min
		term, out := fake(c.parts...)
		got, err := term.MultiSelect(l)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: MultiSelect = %v, %v; want %v", c.name, got, err, c.want)
		}
		if c.min > 0 && !strings.Contains(out.String(), "check at least 1 option") {
			t.Errorf("%s: the problem is missing: %q", c.name, out.String())
		}
	}
	term, out := fake(right, "\r")
	if _, err := term.MultiSelect(List{Message: "Tools:", Options: l.Options}); err != nil || !strings.HasSuffix(out.String(), "? Tools: go, git, task\r\n") {
		t.Errorf("the answer line is missing: %v, %q", err, out.String())
	}
}

func TestListErrors(t *testing.T) {
	for _, l := range []List{
		{Message: "Pick:"},
		{Message: "Pick:", Options: []string{"a"}, Notes: []string{"x", "y"}},
		{Message: "Pick:", Options: []string{"a"}, Default: []int{1}},
		{Message: "Pick:", Options: []string{"a"}, Min: 2},
	} {
		term, out := fake("\r")
		if _, err := term.Select(l); err == nil || errors.Is(err, ErrCancelled) {
			t.Errorf("Select(%+v) = %v; want an error of the list", l, err)
		}
		if out.Len() != 0 {
			t.Errorf("Select(%+v) drew %q before the error", l, out.String())
		}
	}
}

func TestClean(t *testing.T) {
	term, out := fake("\r")
	if _, err := term.Select(List{Message: "Pick\x1b[2J:", Options: []string{"a\x1b]0;x\x07"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "\x1b[2J") || strings.Contains(out.String(), "\x1b]") {
		t.Errorf("a control character of the message or an option reached the screen: %q", out.String())
	}
}

func TestNextPrompt(t *testing.T) {
	// The Terminal keeps what it read after an answer for the next prompt.
	term, _ := fake("a\rb\r")
	first, err1 := term.Input("First:", "", nil)
	second, err2 := term.Input("Second:", "", nil)
	if first != "a" || second != "b" || err1 != nil || err2 != nil {
		t.Errorf("Input = %q, %v and %q, %v; want a and b", first, err1, second, err2)
	}
}

func TestNoTerminal(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "input"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	term := &Terminal{In: f, Out: io.Discard}
	if _, err := term.Input("Name:", "", nil); !errors.Is(err, ErrNoTerminal) {
		t.Errorf("Input = %v; want ErrNoTerminal", err)
	}
	if IsTerminal(f) {
		t.Error("IsTerminal reports a file as a terminal")
	}
}

func TestDraw(t *testing.T) {
	out := &bytes.Buffer{}
	s := &session{out: out, width: 10}
	// The line takes 2 rows of 10 columns, and the cursor stands in column 3 of the second.
	s.draw(frame{lines: []string{strings.Repeat("x", 15), "error"}, cursorLine: 0, cursorCol: 13})
	if want := "\r\x1b[J" + strings.Repeat("x", 15) + "\r\nerror\x1b[1A\r\x1b[3C"; out.String() != want {
		t.Errorf("draw = %q; want %q", out.String(), want)
	}
	if s.up != 1 {
		t.Errorf("up = %d; want 1", s.up)
	}
	out.Reset()
	s.draw(frame{lines: []string{"y"}, cursorLine: -1})
	if want := "\x1b[1A\r\x1b[Jy"; out.String() != want {
		t.Errorf("draw = %q; want %q", out.String(), want)
	}
}

func TestVisible(t *testing.T) {
	s := &session{color: true}
	if n := visible(s.paint(green, "?") + " " + s.paint(bold, "Ä b")); n != 5 {
		t.Errorf("visible = %d; want 5", n)
	}
}
