package api

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// unnamed is who a visitor reads in place of a person, where a page needs a
// word to go on: "Waived by Somebody".
const unnamed = "Somebody"

// requestedBy opens the message of a runner a person drained or removed, with
// their name after it.
const requestedBy = "requested by "

// forReader is v as this caller may read it. A visitor to a public view is told
// what was decided, when and why, and not by whom: the name is an account's,
// and so half of a sign-in. Everybody else reads v whole.
func forReader(ctx context.Context, v any) any {
	if !isVisitor(ctx) {
		return v
	}
	data, err := json.Marshal(v)
	if err != nil {
		return v // writeJSON meets the same error and answers for it.
	}
	narrowed, ok := withoutNames(data)
	if !ok {
		return nil
	}
	return json.RawMessage(narrowed)
}

// withoutNames is an encoded resource without the people in it, and whether it
// could be looked through. The API's answers and the event stream both use it,
// on the encoded form, so that a route and its frame cannot disagree and an
// acceptance or a waiver nested somewhere new is covered without being listed.
func withoutNames(data []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, false
	}
	dropNames(doc)
	out, err := json.Marshal(doc)
	return out, err == nil
}

func dropNames(v any) {
	switch v := v.(type) {
	case []any:
		for _, item := range v {
			dropNames(item)
		}
	case map[string]any:
		for _, key := range []string{"acknowledged_by", "created_by", "retired_by"} {
			delete(v, key)
		}
		if by, ok := v["by"].(string); ok && by != "" {
			v["by"] = unnamed
		}
		if message, ok := v["message"].(string); ok && strings.HasPrefix(message, requestedBy) {
			v["message"] = requestedBy + "somebody"
		}
		for _, field := range v {
			dropNames(field)
		}
	}
}

// mayNameSomebody is the cheap look a frame gets before it is decoded for a
// visitor: these are the busiest frames on the stream and almost none of them
// name anyone.
func mayNameSomebody(data []byte) bool {
	for _, sign := range []string{`"acknowledged_by"`, `"by":"`, requestedBy} {
		if bytes.Contains(data, []byte(sign)) {
			return true
		}
	}
	return false
}
