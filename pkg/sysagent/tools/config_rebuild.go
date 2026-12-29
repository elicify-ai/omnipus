// Omnipus — System Agent Tools
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// The member-by-member rebuild of a raw subtree (Skills & Tools C-19,
// set_config revision 11 and 12). O and N are the JSON of the subtree
// marshaled from the decoded document before and after the typed change;
// R is the raw stored subtree. Nothing here compares two versions of the
// file: O and N come from one read inside the lock.

var configType = reflect.TypeOf(config.Config{})

// docMember is one member of a JSON value: v, and whether it is present.
type docMember struct {
	v  any
	ok bool
}

// rebuildMember applies the rebuild rule to one member of type t (nil when
// the type is unknown, for example a map[string]any value):
//
//   - equal JSON in O and N: the raw form stays, or the member stays absent;
//   - in O, not in N: removed;
//   - in neither: the raw member stays (one the decoder ignores);
//   - an object in O and N with different JSON: rebuilt by this rule,
//     member by member;
//   - any other change: written as in N, a list always as a whole, after
//     the hidden-member check of a changed list.
func rebuildMember(key string, r, o, n docMember, t reflect.Type) (docMember, error) {
	switch {
	case !o.ok && !n.ok:
		return r, nil
	case o.ok && n.ok && jsonEqual(o.v, n.v):
		return r, nil
	case !n.ok:
		return docMember{}, nil
	}
	oObj, oIsObj := o.v.(map[string]any)
	nObj, nIsObj := n.v.(map[string]any)
	if oIsObj && nIsObj {
		rObj, _ := r.v.(map[string]any)
		obj, err := rebuildObject(key, rObj, oObj, nObj, t)
		return docMember{v: obj, ok: true}, err
	}
	if _, isList := n.v.([]any); isList {
		if err := checkListCarriesOver(key, r, o, t); err != nil {
			return docMember{}, err
		}
	}
	return n, nil
}

func rebuildObject(key string, r, o, n map[string]any, t reflect.Type) (map[string]any, error) {
	out := make(map[string]any, max(len(r), len(n)))
	for k, v := range r {
		out[k] = v
	}
	names := map[string]struct{}{}
	for k := range o {
		names[k] = struct{}{}
	}
	for k := range n {
		names[k] = struct{}{}
	}
	for name := range names {
		rawName, rawOK := rawMemberName(r, name)
		rm := docMember{}
		if rawOK {
			rm = docMember{v: r[rawName], ok: true}
		}
		om, oOK := o[name]
		nm, nOK := n[name]
		got, err := rebuildMember(key+"."+name, rm, docMember{v: om, ok: oOK}, docMember{v: nm, ok: nOK}, memberType(t, name))
		if err != nil {
			return nil, err
		}
		target := name
		if rawOK {
			target = rawName
		}
		if got.ok {
			out[target] = got.v
		} else {
			delete(out, target)
		}
	}
	return out, nil
}

// rawMemberName finds the stored spelling of member name: an exact match
// first, then a case-insensitive one, as encoding/json matches names.
func rawMemberName(r map[string]any, name string) (string, bool) {
	if _, ok := r[name]; ok {
		return name, true
	}
	for k := range r {
		if strings.EqualFold(k, name) {
			return k, true
		}
	}
	return "", false
}

// memberType is the Go type of member name of t, or nil when unknown.
func memberType(t reflect.Type, name string) reflect.Type {
	if t == nil {
		return nil
	}
	t = derefType(t)
	switch t.Kind() {
	case reflect.Struct:
		if f, ok := lookupJSONField(t, name); ok {
			return f.Type
		}
	case reflect.Map:
		return t.Elem()
	}
	return nil
}

// checkListCarriesOver refuses a changed list whose stored elements hold a
// member the element type does not recognise, or whose stored and decoded
// lengths differ (C-19 refusal (a)). A member is not recognised when its
// name matches no JSON field of the element type and removing it leaves
// the decoded element unchanged. A list of plain values hides nothing.
func checkListCarriesOver(key string, r, o docMember, t reflect.Type) error {
	raw, ok := r.v.([]any)
	if !r.ok || !ok {
		return nil
	}
	decoded, _ := o.v.([]any)
	if len(raw) != len(decoded) {
		return &config.UnshownFieldsError{Key: key}
	}
	if t == nil {
		return nil
	}
	elem := derefType(derefType(t).Elem())
	if derefType(t).Kind() != reflect.Slice || elem.Kind() != reflect.Struct {
		return nil
	}
	for _, e := range raw {
		obj, isObj := e.(map[string]any)
		if !isObj {
			continue
		}
		for name := range obj {
			if _, known := lookupJSONField(elem, name); known {
				continue
			}
			if !memberChangesDecode(elem, obj, name) {
				return &config.UnshownFieldsError{Key: key}
			}
		}
	}
	return nil
}

// memberChangesDecode reports whether removing member name from obj
// changes how obj decodes as elem (an older spelling the element's own
// decoder reads changes it, so it counts as recognised).
func memberChangesDecode(elem reflect.Type, obj map[string]any, name string) bool {
	with, err1 := decodeAs(elem, obj)
	without := make(map[string]any, len(obj))
	for k, v := range obj {
		if k != name {
			without[k] = v
		}
	}
	less, err2 := decodeAs(elem, without)
	if err1 != nil || err2 != nil {
		return true // a decode error is not a hidden member; the save's own decode reports it
	}
	return !jsonEqual(with, less)
}

func decodeAs(t reflect.Type, v any) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	ptr := reflect.New(t)
	if err := json.Unmarshal(raw, ptr.Interface()); err != nil {
		return nil, err
	}
	return toDocValue(ptr.Interface())
}

func jsonEqual(a, b any) bool {
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ja) == string(jb)
}

// canonicalPath resolves key segments against the marshaled document tree:
// each segment becomes the member name the encoder writes (exact match
// first, then case-insensitive). ok is false when a segment names nothing.
func canonicalPath(tree map[string]any, segs []string) ([]string, bool) {
	out := make([]string, 0, len(segs))
	cur := tree
	for i, seg := range segs {
		name, ok := rawMemberName(cur, seg)
		if !ok {
			return nil, false
		}
		out = append(out, name)
		if i == len(segs)-1 {
			break
		}
		next, isObj := cur[name].(map[string]any)
		if !isObj {
			return nil, false
		}
		cur = next
	}
	return out, true
}

// memberAt returns the member at path in tree.
func memberAt(tree map[string]any, path []string) docMember {
	var cur any = tree
	for _, seg := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			return docMember{}
		}
		name, found := rawMemberName(obj, seg)
		if !found {
			return docMember{}
		}
		cur = obj[name]
	}
	return docMember{v: cur, ok: true}
}

// typeAt is the Go type at path from config.Config, or nil when unknown.
func typeAt(path []string) reflect.Type {
	t := configType
	for _, seg := range path {
		t = memberType(t, seg)
		if t == nil {
			return nil
		}
	}
	return t
}

// placeMember writes got at path into doc (creating parent objects, using
// the stored spelling of each member), or removes it when got is absent.
func placeMember(doc map[string]any, path []string, got docMember) error {
	cur := doc
	for i, seg := range path {
		name, found := rawMemberName(cur, seg)
		if !found {
			name = seg
		}
		if i == len(path)-1 {
			if got.ok {
				cur[name] = got.v
			} else {
				delete(cur, name)
			}
			return nil
		}
		next, isObj := cur[name].(map[string]any)
		if !isObj {
			if found && cur[name] != nil {
				return fmt.Errorf("config.json: %s is not an object", strings.Join(path[:i+1], "."))
			}
			next = map[string]any{}
			cur[name] = next
		}
		cur = next
	}
	return nil
}

// rebuildSubtree rebuilds the raw subtree of doc at path from old and next
// (the decoded document before and after the typed change) and returns it.
func rebuildSubtree(key string, doc map[string]any, oldTree, nextTree map[string]any, path []string) (docMember, error) {
	return rebuildMember(key, memberAt(doc, path), memberAt(oldTree, path), memberAt(nextTree, path), typeAt(path))
}

// cloneDoc deep-copies a decoded JSON document.
func cloneDoc(m map[string]any) (map[string]any, error) {
	v, err := toDocValue(m)
	if err != nil {
		return nil, err
	}
	out, _ := v.(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// replaceDoc makes m hold exactly the members of next.
func replaceDoc(m, next map[string]any) {
	for k := range m {
		delete(m, k)
	}
	for k, v := range next {
		m[k] = v
	}
}

// setConfigOperation is set_config's named operation (C-19 revision 11 and
// 12). Inside the change: old is the document decoded as the load decodes
// it, next a clone of old that typed (the existing checks and dotSet)
// changes; the raw subtree at the key is rebuilt from the marshaled old and
// next; the rebuilt document is decoded afresh and the value at the key must
// equal next's, or the save is refused with *config.UnshownFieldsError.
// Everything outside the key stays as stored.
func setConfigOperation(m map[string]any, key string, typed func(*config.Config) error) error {
	old, err := config.DecodeDocument(m)
	if err != nil {
		return err
	}
	next, err := old.Clone()
	if err != nil {
		return err
	}
	if err = typed(next); err != nil {
		return err
	}
	oldTree, err := configToMap(old)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	nextTree, err := configToMap(next)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	segs := configKeySegments(old, key)
	path, ok := canonicalPath(nextTree, segs)
	if !ok {
		if path, ok = canonicalPath(oldTree, segs); !ok {
			if isImageModelKey(segs) {
				return nil // cleared while none was chosen
			}
			return fmt.Errorf("key %q not found", key)
		}
	}
	got, err := rebuildSubtree(key, m, oldTree, nextTree, path)
	if err != nil {
		return err
	}
	candidate, err := cloneDoc(m)
	if err != nil {
		return err
	}
	if err = placeMember(candidate, path, got); err != nil {
		return err
	}
	check, err := config.DecodeDocument(candidate)
	if err != nil {
		return err
	}
	checkTree, err := configToMap(check)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	want, have := memberAt(nextTree, path), memberAt(checkTree, path)
	if want.ok != have.ok || !jsonEqual(want.v, have.v) {
		return &config.UnshownFieldsError{Key: key}
	}
	replaceDoc(m, candidate)
	return nil
}
