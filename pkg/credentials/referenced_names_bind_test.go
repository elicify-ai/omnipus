package credentials

// #1094: binds worker21's RED rows (referenced_names_red_test.go) to the real
// export, as that file's header prescribes. No assertion lives here.
func init() {
	worker21ReferencedNamesImplementation = ReferencedNames
}
