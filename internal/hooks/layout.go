package hooks

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
)

// render gives the text to write for doc, the document a tool's settings
// file holds once csaw has added or removed its hooks, given the text the
// file holds now.
//
// The file is the user's. It has their permissions, their model, hooks of
// their own, laid out the way they or their tool wrote it. csaw changes
// one array in it, and the rest comes back byte for byte: the order of the
// keys, a number as it is written (a long one is not rounded to what a
// float holds), a command with && in it as && and not as &&.
// Written from the decoded document alone, as it used to be, the whole
// file was sorted and spelled again, and taking csaw's hooks back out did
// not give back the file there was before.
//
// Only what changed is written new. A value that reads the same as it did
// is copied as it stands. In an object or an array that changed, what is
// still there stays where it is with the text around it, what is gone is
// cut out, and what is new goes after the last, led up to and indented the
// way the file does it. A file with nothing in it, or one render cannot
// follow, is written from the document as before.
func render(original []byte, doc map[string]any) []byte {
	plain := func() []byte {
		l := layout{unit: "  ", newline: "\n"}
		return append(l.fresh(doc, 0), '\n')
	}
	body := bytes.TrimSpace(original)
	if len(body) == 0 {
		return plain()
	}
	start := bytes.Index(original, body)
	l := layout{unit: indentUnit(body), newline: "\n"}
	if bytes.Contains(original, []byte("\r\n")) {
		l.newline = "\r\n"
	}
	var out []byte
	out = append(out, original[:start]...)
	out = append(out, l.value(doc, body, 0)...)
	out = append(out, original[start+len(body):]...)

	// What is written must read back as doc. If it does not, this code
	// misread the file's layout, and the plain form is the safe one.
	var back any
	if err := json.Unmarshal(out, &back); err != nil || canonical(back) != canonical(doc) {
		return plain()
	}
	return out
}

// layout is how a file indents and ends its lines.
type layout struct {
	unit    string
	newline string
}

// indentUnit is the whitespace a document indents one level with: what
// stands before its first member when that is on a line of its own, and
// two spaces otherwise.
func indentUnit(body []byte) string {
	if len(body) < 2 || body[0] != '{' {
		return "  "
	}
	rest := body[1:]
	space := rest[:len(rest)-len(bytes.TrimLeft(rest, " \t\r\n"))]
	lineStart := bytes.LastIndexByte(space, '\n')
	if lineStart < 0 {
		return "  "
	}
	unit := string(space[lineStart+1:])
	if unit == "" || strings.Trim(unit, " ") != "" && strings.Trim(unit, "\t") != "" {
		return "  "
	}
	return unit
}

// value is the text for v, which stands where raw stood. level is how far
// the line it starts on is indented. raw is nil for a value that is new.
func (l layout) value(v any, raw []byte, level int) []byte {
	if raw != nil && sameValue(raw, v) {
		return raw
	}
	switch typed := v.(type) {
	case map[string]any:
		if was, ok := readSequence(raw, '{'); ok {
			return l.object(typed, was, level)
		}
	case []any:
		if was, ok := readSequence(raw, '['); ok {
			return l.array(typed, was, level)
		}
	}
	return l.fresh(v, level)
}

// sameValue reports whether raw reads as v.
func sameValue(raw []byte, v any) bool {
	var was any
	if err := json.Unmarshal(raw, &was); err != nil {
		return false
	}
	return canonical(was) == canonical(v)
}

// sequence is an object or an array as its text has it: the items in the
// order they stand, each with the text that leads up to it, and the text
// from the last item to the closing bracket. Put back together in order
// they are the text, byte for byte.
type sequence struct {
	items []item
	tail  []byte
}

// item is one member of an object or one element of an array.
type item struct {
	// lead is everything from the end of the item before, or from the
	// opening bracket for the first, up to this item: the bracket or the
	// comma, and the line break and indentation the file uses.
	lead []byte
	// key is a member's name, and head its name as written with the colon
	// and any space up to the value. Both are empty for an element.
	key  string
	head []byte
	// value is the item's value as written.
	value []byte
}

// readSequence reads the object or array that raw holds, which opens with
// the bracket given. ok is false when raw is not that.
func readSequence(raw []byte, open byte) (seq sequence, ok bool) {
	if len(raw) == 0 || raw[0] != open {
		return sequence{}, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return sequence{}, false
	}
	at := 0
	for decoder.More() {
		var it item
		start := -1
		if open == '{' {
			token, err := decoder.Token()
			key, isKey := token.(string)
			if err != nil || !isKey {
				return sequence{}, false
			}
			// The decoder is just past the key. Where the key begins is
			// found from the text before it: the bracket or the comma,
			// then space.
			keyEnd := int(decoder.InputOffset())
			start = at + len(raw[at:keyEnd]) - len(bytes.TrimLeft(raw[at:keyEnd], "{, \t\r\n"))
			if start >= keyEnd || raw[start] != '"' {
				return sequence{}, false
			}
			it.key = key
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return sequence{}, false
		}
		end := int(decoder.InputOffset())
		valueStart := end - len(value)
		if valueStart < at || !bytes.Equal(raw[valueStart:end], value) {
			return sequence{}, false
		}
		if open == '[' {
			start = valueStart
		}
		it.lead, it.head, it.value = raw[at:start], raw[start:valueStart], value
		seq.items = append(seq.items, it)
		at = end
	}
	if _, err := decoder.Token(); err != nil {
		return sequence{}, false
	}
	seq.tail = raw[at:]
	return seq, true
}

// part is one item of a sequence as it is to be written: an item that
// stood there (was), or a new one.
type part struct {
	was   *item
	head  []byte
	value []byte
}

// join writes a sequence that stood as seq and now holds parts. An item
// that stood there keeps the text that led up to it, so a file's blank
// lines and its way of spacing stay; a new one is led up to the way the
// first item is.
func (l layout) join(seq sequence, parts []part, open byte, level int) []byte {
	closing := byte('}')
	if open == '[' {
		closing = ']'
	}
	if len(parts) == 0 {
		return []byte{open, closing}
	}
	var out bytes.Buffer
	if len(seq.items) == 0 {
		// Nothing stood here to take a layout from.
		out.WriteByte(open)
		for i, p := range parts {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(l.newline + strings.Repeat(l.unit, level+1))
			out.Write(p.head)
			out.Write(p.value)
		}
		out.WriteString(l.newline + strings.Repeat(l.unit, level))
		out.WriteByte(closing)
		return out.Bytes()
	}
	first := seq.items[0].lead
	between := append([]byte{','}, first[1:]...)
	for i, p := range parts {
		switch {
		case i == 0:
			out.Write(first)
		case p.was != nil && p.was != &seq.items[0]:
			out.Write(p.was.lead)
		default:
			out.Write(between)
		}
		out.Write(p.head)
		out.Write(p.value)
	}
	out.Write(seq.tail)
	return out.Bytes()
}

// object is the text for an object that stood as seq and now holds v. A
// member that is still there stays where it is, one that is gone is cut
// out, and a new one goes after the last.
func (l layout) object(v map[string]any, seq sequence, level int) []byte {
	// A key written twice counts where it stands last, as it does for
	// every reader of the file.
	last := make(map[string]int, len(seq.items))
	for i := range seq.items {
		last[seq.items[i].key] = i
	}
	var parts []part
	for i := range seq.items {
		was := &seq.items[i]
		if now, still := v[was.key]; still && last[was.key] == i {
			parts = append(parts, part{was: was, head: was.head, value: l.value(now, was.value, level+1)})
		}
	}
	var added []string
	for key := range v {
		if _, stood := last[key]; !stood {
			added = append(added, key)
		}
	}
	sort.Strings(added)
	// A new member puts its colon the way the file does.
	colon := []byte(": ")
	if len(seq.items) > 0 {
		head := seq.items[0].head
		colon = head[bytes.LastIndexByte(head, '"')+1:]
	}
	for _, key := range added {
		parts = append(parts, part{head: append(l.fresh(key, 0), colon...), value: l.fresh(v[key], level+1)})
	}
	return l.join(seq, parts, '{', level)
}

// array is the text for an array that stood as seq and now holds v. An
// element that was there before is written as it stood.
func (l layout) array(v []any, seq sequence, level int) []byte {
	was := make([]string, len(seq.items))
	for i := range seq.items {
		var decoded any
		if err := json.Unmarshal(seq.items[i].value, &decoded); err == nil {
			was[i] = canonical(decoded)
		}
	}
	used := make([]bool, len(seq.items))
	parts := make([]part, 0, len(v))
	for _, element := range v {
		key := canonical(element)
		p := part{}
		for j := range seq.items {
			if !used[j] && was[j] == key {
				used[j] = true
				p.was, p.value = &seq.items[j], seq.items[j].value
				break
			}
		}
		if p.was == nil {
			p.value = l.fresh(element, level+1)
		}
		parts = append(parts, p)
	}
	return l.join(seq, parts, '[', level)
}

// fresh is the text for a value csaw writes new, starting on a line
// indented to level. It is spelled as it reads: no & for &.
func (l layout) fresh(v any, level int) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent(strings.Repeat(l.unit, level), l.unit)
	if err := encoder.Encode(v); err != nil {
		content, _ := json.Marshal(v)
		return content
	}
	text := bytes.TrimRight(out.Bytes(), "\n")
	if l.newline != "\n" {
		text = bytes.ReplaceAll(text, []byte("\n"), []byte(l.newline))
	}
	return text
}
