package behavior

import "reflect"

// contractFields are the WriteContract fields a write-contract probe
// measures: where a resource is written and what a write must carry. Every
// other field is a fact another probe owns -- a range, an enum vocabulary,
// per-branch applicability -- and a write-contract probe must neither
// compare it nor overwrite it.
//
// A new WriteContract field is a fact unless it is named here. That default
// is the safe one: a fact field left out of a hand-kept list once made every
// network write-contract comparison report drift, and would have let a
// write-contract record run erase another probe's measurement.
var contractFields = map[string]bool{
	"NotServed":            true,
	"CreateVerb":           true,
	"CreatePath":           true,
	"UpdateVerb":           true,
	"UpdatePath":           true,
	"RequiredOnCreate":     true,
	"RequiredOnUpdate":     true,
	"RequiredOnCreateWhen": true,
	"MinItems":             true,
}

// WithoutFacts returns w with every fact field cleared, leaving only what a
// write-contract probe measures.
func (w WriteContract) WithoutFacts() WriteContract {
	v := reflect.ValueOf(&w).Elem()
	t := v.Type()
	for i := range t.NumField() {
		if !contractFields[t.Field(i).Name] {
			v.Field(i).SetZero()
		}
	}
	return w
}

// KeepFacts returns w with every fact field taken from recorded, so a
// write-contract probe records its own measurement without losing the facts
// other probes recorded on the same resource.
func (w WriteContract) KeepFacts(recorded WriteContract) WriteContract {
	v := reflect.ValueOf(&w).Elem()
	r := reflect.ValueOf(recorded)
	t := v.Type()
	for i := range t.NumField() {
		if !contractFields[t.Field(i).Name] {
			v.Field(i).Set(r.Field(i))
		}
	}
	return w
}
