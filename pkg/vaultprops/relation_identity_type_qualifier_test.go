// Omnipus — issue #2362, Change 2: a record WITH an explicit
// record number is identified by TYPE plus number, not by the number alone.
// The ratified path fallback (relation-identity-path-fallback-2026-09-07)
// stays exactly as it is: explicit number wins over path, `path:`+path is the
// fallback, unresolved stays unresolved.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package vaultprops

import "strconv"

// typeNumberID is this test's declared reading of #2362's "type
// plus number": the record's declared type joined to its record id by a
// colon — `"partner":0002` — with the type written through strconv.Quote so
// its end is unmistakable, the same scheme-prefix style the ratified path
// fallback already uses (`path:` + path). The join spelling is a declared
// reading: #2362 names the rule but
// not the spelling, so if the fix spells it differently, this one helper and
// the five expectations edited in relation_resolver_test.go are the only
// lines to reconcile.
func typeNumberID(recordType, id string) string {
	return strconv.Quote(recordType) + ":" + id
}
