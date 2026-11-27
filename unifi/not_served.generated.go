// Code generated from schemas/behavior.json
// DO NOT EDIT.

package unifi

// NotServedOn records a collection a UniFi Network release no longer serves:
// the release measured, and the reply to a known-good create, as observed.
type NotServedOn struct {
	Release  string
	Observed string
}

// NotServed lists, per generated type, the collections the captured release
// does not serve. On older releases the same types are served as before; the
// create there is unaffected, and on the listed release a create that is
// acknowledged without being stored fails with ErrCreateNotStored.
var NotServed = map[string]NotServedOn{
	"ChannelPlan":  {Release: "11.0.104", Observed: "known-good create refused: HTTP 500 no reason given"},
	"DpiApp":       {Release: "11.0.104", Observed: "known-good create answered HTTP 200 with no _id and stored nothing"},
	"DpiGroup":     {Release: "11.0.104", Observed: "known-good create refused: HTTP 400 api.err.InvalidValue"},
	"FirewallRule": {Release: "11.0.104", Observed: "known-good create answered HTTP 200 with no _id and stored nothing"},
	"WLANGroup":    {Release: "11.0.104", Observed: "known-good create refused: HTTP 400 api.err.InvalidObject"},
}
