package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// ErrNoFirewallZones reports a zone-based firewall migration that left the
// site with no zones. The controller answers the migrate request with 204
// either way; only the zone collection shows whether it did anything.
var ErrNoFirewallZones = errors.New("the site has no firewall zones after the zone-based firewall migration")

// zoneMigrationChecks is how many times MigrateZoneBasedFirewall reads the
// zone collection before giving up on it.
const zoneMigrationChecks = 5

// zoneMigrationCheckInterval is the wait between those reads. It is a var so
// tests can shorten it; production code never changes it.
var zoneMigrationCheckInterval = 2 * time.Second

// MigrateZoneBasedFirewall switches site onto the zone-based firewall and
// returns the site's zones once the migration has created them.
//
// Until a site is migrated its firewall/zone collection is not writable:
// every zone write fails looking up the site's hotspot zone, which only the
// migration creates. The migration runs with no gateway adopted, creates the
// six default zones (internal, external, gateway, vpn, hotspot, dmz) and
// converts any existing firewall and traffic rules into policies. Calling it
// on a site that is already migrated changes nothing.
//
// The request carries the JSON literal null as its body, the shape the
// controller has been measured to accept. A 404 is not a failure on its own:
// Network 11 creates every site zone-based and no longer serves the migrate
// route, so the zone read decides. That read is the only real evidence. A
// controller in a non-MongoDB database mode wires a migration that answers
// 204 and does nothing, which shows up here as ErrNoFirewallZones. The zones
// are read up to five times, two seconds apart, before giving up.
func (c *ApiClient) MigrateZoneBasedFirewall(ctx context.Context, site string) ([]FirewallZone, error) {
	err := c.do(ctx, http.MethodPost, fmt.Sprintf("v2/api/site/%s/firewall/migrate", site), json.RawMessage("null"), nil)
	var notFound *NotFoundError
	if err != nil && !errors.As(err, &notFound) {
		return nil, fmt.Errorf("migrate site %s to the zone-based firewall: %w", site, err)
	}

	var lastErr error
	for check := range zoneMigrationChecks {
		if check > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(zoneMigrationCheckInterval):
			}
		}
		zones, err := c.ListFirewallZone(ctx, site)
		switch {
		case err != nil:
			lastErr = fmt.Errorf("list firewall zones on site %s after the migration: %w", site, err)
		case len(zones) == 0:
			lastErr = fmt.Errorf("site %s: %w", site, ErrNoFirewallZones)
		default:
			return zones, nil
		}
	}
	return nil, lastErr
}
