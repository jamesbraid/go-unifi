package controllertest

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// sharedEnv opts MutatingHarness into one controller per test binary, with
// a fresh site per test function in place of a fresh container.
//
// It exists for the seeded UniFi OS lane, the only one that can run Network
// 11. A seeded console takes 40 to 60 seconds to boot against the
// simulation image's 25, and the suite boots one per test function, so a
// per-test container multiplies that by every probe in the package. Site
// isolation is what makes sharing safe, and it holds only for state that
// lives in a site: settings, networks, firewall objects, DNS records.
// Anything controller-wide -- admins, the super site, site management,
// device adoption -- stays on PrivateMutatingHarness.
// TestIntegrationSharedSitesAreIsolated is the proof the rest relies on.
const sharedEnv = "UNIFI_TEST_SHARED_CONTROLLER"

// sharedBootTimeout bounds the one boot every shared test waits on.
const sharedBootTimeout = 20 * time.Minute

var shared struct {
	once    sync.Once
	c       *Controller
	s       *Session
	bootErr string
}

// detached is the testing.TB a shared controller boots under. Its failures
// still land on the test that triggered the boot, but its cleanups are
// dropped: the container must outlive that test. Ryuk, which testcontainers
// starts beside every container, removes it when the test binary exits.
type detached struct{ *testing.T }

func (detached) Cleanup(func()) {}

// sharedController boots the package's controller on first use and returns
// it, with one session every test shares. A boot that failed fails every
// later caller too, with the first failure's message, rather than retrying
// a boot that is going to fail the same way.
func sharedController(t *testing.T) (*Controller, *Session) {
	t.Helper()
	// Ryuk is the only thing that removes a shared controller, so without it
	// every run would leave a console and its network behind.
	if strings.EqualFold(os.Getenv("TESTCONTAINERS_RYUK_DISABLED"), "true") {
		t.Fatalf("%s needs ryuk to remove the shared controller, but TESTCONTAINERS_RYUK_DISABLED=true; "+
			"unset one of them", sharedEnv)
	}
	shared.once.Do(func() {
		ok := false
		defer func() {
			if !ok {
				shared.bootErr = "shared controller failed to boot; see the first test that used it"
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), sharedBootTimeout)
		defer cancel()
		d := detached{t}
		shared.c = StartForHarness(ctx, d)
		shared.s = shared.c.NewSession(ctx, d)
		ok = true
	})
	if shared.bootErr != "" {
		t.Fatal(shared.bootErr)
	}
	return shared.c, shared.s
}

// siteSeq numbers the sites shared tests create, so each name says which
// run made it and none collide.
var siteSeq struct {
	sync.Mutex
	n int
}

// freshSite creates a site for one test and removes it when the test ends.
// The returned name is the short site name the API addresses, which the
// controller picks itself; desc is only what the UI shows.
func freshSite(ctx context.Context, t *testing.T, s *Session) string {
	t.Helper()
	siteSeq.Lock()
	siteSeq.n++
	desc := fmt.Sprintf("probe-%d-%d", os.Getpid(), siteSeq.n)
	siteSeq.Unlock()

	body, status, err := s.PostJSON(ctx, "/api/s/default/cmd/sitemgr", map[string]any{"cmd": "add-site", "desc": desc})
	if err != nil || status != 200 {
		t.Fatalf("add-site %s: HTTP %d: %v %v", desc, status, body, err)
	}
	name, id := siteFromReply(body)
	if name == "" || id == "" {
		t.Fatalf("add-site %s answered no site name and id: %v", desc, body)
	}
	awaitSiteAccess(ctx, t, s, name)
	t.Cleanup(func() {
		// A fresh context: the test's own may already be cancelled, and a
		// site left behind would be read by the isolation proof as leakage.
		dctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, status, err := s.PostJSON(dctx, "/api/s/default/cmd/sitemgr", map[string]any{"cmd": "delete-site", "site": id}); err != nil || status != 200 {
			t.Errorf("delete-site %s (%s): HTTP %d: %v", name, id, status, err)
		}
	})
	return name
}

// siteFromReply reads the new site's short name and _id from add-site's
// {"meta":...,"data":[{...}]} answer.
func siteFromReply(body any) (name, id string) {
	m, _ := body.(map[string]any)
	data, _ := m["data"].([]any)
	if len(data) == 0 {
		return "", ""
	}
	site, _ := data[0].(map[string]any)
	name, _ = site["name"].(string)
	id, _ = site["_id"].(string)
	return name, id
}

// siteAccessTimeout bounds the wait for a new site to accept the session.
const siteAccessTimeout = time.Minute

// awaitSiteAccess waits until the new site answers the session. Measured on
// Network 11.0.104 with an API key: about half of new sites answer HTTP 401
// api.err.NoSiteContext for roughly ten seconds after add-site, then work,
// and a delete-site in that window is refused with 403. A probe that started
// at once would fail for a reason that has nothing to do with what it
// measures.
func awaitSiteAccess(ctx context.Context, t *testing.T, s *Session, site string) {
	t.Helper()
	deadline := time.Now().Add(siteAccessTimeout)
	refreshed := false
	for {
		_, status, err := s.GetJSON(ctx, "/api/s/"+site+"/stat/sysinfo")
		if err == nil && status == 200 {
			if refreshed {
				t.Logf("new site %s answered only after the UniFi OS session logged in again", site)
			}
			return
		}
		// On the UniFi OS 5.1.42 harness, which logs in with SSO, a new site
		// refused the session with 401 for the whole minute on a forge run.
		// The likeliest reason is that the console grants the session only
		// the sites that existed at login, so log in once more, half way
		// through, and say whether that is what opened it.
		if !refreshed && status == http.StatusUnauthorized && time.Until(deadline) < siteAccessTimeout/2 {
			refreshed = true
			if ok, rerr := s.RefreshUOS(ctx); ok {
				t.Logf("new site %s still answers 401 after %s; logging the UniFi OS session in again (%v)",
					site, siteAccessTimeout/2, rerr)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("new site %s still refuses the session after %s: HTTP %d: %v", site, siteAccessTimeout, status, err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for site %s: %v", site, ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}
