package behavior

import (
	"reflect"
	"testing"
)

// TestWithoutFactsClearsEveryFactField fills every WriteContract field and
// checks that WithoutFacts keeps exactly the contract fields, so a fact field
// added later is cleared without anyone listing it.
func TestWithoutFactsClearsEveryFactField(t *testing.T) {
	full := filledWriteContract(t)
	got := reflect.ValueOf(full.WithoutFacts())
	typ := got.Type()
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		if contractFields[name] == got.Field(i).IsZero() {
			t.Errorf("WithoutFacts: field %s zero=%v, want kept=%v", name, got.Field(i).IsZero(), contractFields[name])
		}
	}
}

// TestKeepFactsTakesEveryFactFieldFromTheRecord checks the record-side half:
// a write-contract measurement keeps every fact another probe recorded.
func TestKeepFactsTakesEveryFactFieldFromTheRecord(t *testing.T) {
	recorded := filledWriteContract(t)
	got := reflect.ValueOf(WriteContract{CreateVerb: "PUT"}.KeepFacts(recorded))
	want := reflect.ValueOf(recorded)
	typ := got.Type()
	for i := range typ.NumField() {
		name := typ.Field(i).Name
		if contractFields[name] {
			continue
		}
		if !reflect.DeepEqual(got.Field(i).Interface(), want.Field(i).Interface()) {
			t.Errorf("KeepFacts dropped fact field %s", name)
		}
	}
	if got.FieldByName("CreateVerb").String() != "PUT" {
		t.Error("KeepFacts overwrote the measured CreateVerb")
	}
}

// filledWriteContract sets every field of a WriteContract to a non-zero value.
func filledWriteContract(t *testing.T) WriteContract {
	t.Helper()
	var w WriteContract
	v := reflect.ValueOf(&w).Elem()
	for i := range v.NumField() {
		f := v.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		case reflect.Slice:
			s := reflect.MakeSlice(f.Type(), 1, 1)
			f.Set(s)
		case reflect.Map:
			m := reflect.MakeMap(f.Type())
			m.SetMapIndex(reflect.New(f.Type().Key()).Elem(), reflect.New(f.Type().Elem()).Elem())
			f.Set(m)
		default:
			t.Fatalf("filledWriteContract: no filler for field %s of kind %s", v.Type().Field(i).Name, f.Kind())
		}
	}
	return w
}
