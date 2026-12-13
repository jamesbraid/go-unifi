package main

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// Two chunks of one webpack build. The enums live in modules 1 and 2, and
// chunk B carries its own copy of module 1 with every local renamed, as
// webpack's minifier does. Module 3 is the network form's serialiser.
const (
	uiChunkA = `(self.webpackChunkx=self.webpackChunkx||[]).push([[1],{
1(e,t,n){"use strict";var r;n.d(t,{EF:()=>r}),function(e){e.WIREGUARD_CLIENT="wireguard-client",e.OPEN_VPN="openvpn-client"}(r||(r={}))},
2(e,t,n){"use strict";var o;n.d(t,{hS:()=>o}),function(e){e.MANUAL="manual",e.FILE="file"}(o||(o={}))},
3(e,t,n){"use strict";var A=n(1),p=n(2);const s=n=>({
  purpose:"vpn-client",vpn_type:n.vpn_type,name:n.name,
  wireguard_client_mode:n.vpn_type===A.EF.WIREGUARD_CLIENT?n.setup_mode:void 0,
  x_wireguard_private_key:n.vpn_type===A.EF.WIREGUARD_CLIENT&&n.setup_mode===p.hS.MANUAL?n.key:void 0,
  openvpn_mode:n.vpn_type===A.EF.NOT_A_CONSTANT?n.mode:void 0,
  dns:n.custom?n.dns:"auto",
  domain_name:n.vpn_type===A.EF.OPEN_VPN||n.vpn_type==="l2tp-server"?n.domain:void 0,
  route_distance:n.vpn_type!==A.EF.OPEN_VPN?n.distance:void 0
})}}]);`
	uiChunkB = `(self.webpackChunkx=self.webpackChunkx||[]).push([[2],{
1(a,b,c){"use strict";var q;c.d(b,{EF:()=>q}),function(z){z.WIREGUARD_CLIENT="wireguard-client",z.OPEN_VPN="openvpn-client"}(q||(q={}))}
}]);`
)

func uiFixtureWire() map[string]bool {
	wire := map[string]bool{}
	for _, k := range []string{
		"purpose", "vpn_type", "name", "wireguard_client_mode", "x_wireguard_private_key",
		"openvpn_mode", "dns", "domain_name", "route_distance",
	} {
		wire[k] = true
	}
	return wire
}

func TestUISendsWhenReadsTheSerialiser(t *testing.T) {
	b := newUIBundle()
	require.NoError(t, b.addFile([]byte(uiChunkA)))
	require.NoError(t, b.addFile([]byte(uiChunkB)))
	require.Empty(t, b.dupes, "a module copied into a second chunk under new local names is the same module")

	got := b.sendsWhen(uiFixtureWire(), []string{"purpose", "vpn_type"}, 3)
	require.Equal(t, map[string][]map[string]string{
		// setup_mode is the form's name; the same literal writes it to
		// wireguard_client_mode, so that is the published key.
		"wireguard_client_mode":   {{"vpn_type": "wireguard-client"}},
		"x_wireguard_private_key": {{"vpn_type": "wireguard-client", "wireguard_client_mode": "manual"}},
		// A top-level || is two conditions; a bare string needs no enum.
		"domain_name": {{"vpn_type": "openvpn-client"}, {"vpn_type": "l2tp-server"}},
	}, got)
	// Left out, as the rules say: openvpn_mode compares against a constant
	// the enum lacks, dns is sent either way, and route_distance's !== says
	// when the field is absent, not where it belongs.
}

func TestUISendsWhenDropsAnAmbiguousModule(t *testing.T) {
	// A second module 2 whose enum differs: nothing may resolve through it.
	conflict := `(self.webpackChunkx=self.webpackChunkx||[]).push([[3],{
2(e,t,n){"use strict";var o;n.d(t,{hS:()=>o}),function(e){e.MANUAL="MANUAL"}(o||(o={}))}
}]);`
	b := newUIBundle()
	require.NoError(t, b.addFile([]byte(uiChunkA)))
	require.NoError(t, b.addFile([]byte(conflict)))
	require.True(t, b.dupes["2"])

	got := b.sendsWhen(uiFixtureWire(), []string{"purpose", "vpn_type"}, 3)
	require.NotContains(t, got, "x_wireguard_private_key")
	require.Contains(t, got, "wireguard_client_mode")
}

// TestRecordedUISendsWhenFloor pins what the floor's UI bundle yields, so a
// reader change that loses conditions shows here rather than as a smaller
// published fact.
func TestRecordedUISendsWhenFloor(t *testing.T) {
	got, err := loadUISendsWhen(filepath.Join("..", "..", "schemas", "floor", "fields"))
	require.NoError(t, err)
	network := got["Network"]
	require.Len(t, network, 52)
	require.Equal(t, []map[string]string{{"vpn_type": "wireguard-client", "wireguard_client_mode": "manual"}},
		network["x_wireguard_private_key"])
	require.Equal(t, []map[string]string{{"vpn_type": "wireguard-client", "wireguard_client_mode": "file"}},
		network["wireguard_client_configuration_file"])
}
