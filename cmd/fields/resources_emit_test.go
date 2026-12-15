package main

import (
	"slices"
	"testing"
)

func TestResourceIndexFollowsTheOverrides(t *testing.T) {
	r := NewResource("Thing", "thingconf")
	base := r.Types["Thing"]
	base.Fields["Name"] = NewFieldInfo("Name", "name", "string", "", false, false, false, "")
	// Sorted to the top like the envelope, but the resource's own field.
	base.Fields[" MAC"] = NewFieldInfo("MAC", "mac", "string", "", true, false, false, "")
	// An override that retags the id and removes the site.
	base.Fields["   ID"].JSONName = "id"
	delete(base.Fields, "   SiteID")

	got := resourceIndex(r)
	if got.Collection != "thingconf" {
		t.Errorf("collection = %q, want thingconf", got.Collection)
	}
	want := []string{"attr_hidden", "attr_hidden_id", "attr_no_delete", "attr_no_edit", "id"}
	if !slices.Equal(got.Envelope, want) {
		t.Errorf("envelope = %v, want %v", got.Envelope, want)
	}
}
