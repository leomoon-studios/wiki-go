package handlers

import (
	"net/url"
	"testing"
	"wiki-go/internal/basepath"
)

func TestOIDCLoginDestination(t *testing.T) {
	old := basepath.Get()
	t.Cleanup(func() { basepath.Set(old) })
	for _, tc := range []struct{ base, input, want string }{
		{"", "/guide?x=1#heading", "/guide?x=1#heading"},
		{"/wiki", "/wiki/guide?x=1#heading", "/guide?x=1#heading"},
		{"/wiki", "/wiki/wiki/guide", "/wiki/guide"},
		{"/wiki", "/wiki?x=1", "/?x=1"},
		{"/wiki", "/wiki/", "/"},
		{"/wiki", "/outside", "/"},
		{"/wiki", "/wikiext/guide", "/"},
		{"/wiki", "/wiki/a%20b?x=%2F#title", "/a%20b?x=%2F#title"},
		{"/docs/wiki", "/docs/wiki/guide", "/guide"},
		{"/docs/wiki", "/docs%2fwiki%2fguide", "/guide"},
		{"/docs/wiki", "/docs%2fwiki/guide%20x", "/guide%20x"},
		{"/docs/wiki", "/docs/wiki/docs/wiki/guide", "/docs/wiki/guide"},
		{"/wiki", "https://evil.test/", "/"},
		{"/wiki", "//evil.test", "/"},
		{"/wiki", "/wiki//evil.test", "/"},
		{"/wiki", "/wiki/%2f%2fevil.test", "/"},
		{"/wiki", "/wiki/%5cevil.test", "/"},
		{"/wiki", "/wiki/%0aguide", "/"},
		{"/wiki", "/wiki/%2e%2e/outside", "/"},
		{"/wiki", "/wiki/../outside", "/"},
		{"/wiki", "/wiki/%zz", "/"},
	} {
		t.Run(tc.base+tc.input, func(t *testing.T) {
			basepath.Set(tc.base)
			if got := oidcLoginDestination(tc.input); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestOIDCDirectRelativeDestination(t *testing.T) {
	p, _ := oidcFixture(t, nil)
	old := basepath.Get()
	basepath.Set("/wiki")
	t.Cleanup(func() { basepath.Set(old) })
	p.UserInfo = map[string]any{"preferred_username": "alice"}
	for _, dest := range []string{"/guide?x=1#heading", "/wiki/guide"} {
		_, cb := runSSO(t, p, dest)
		if cb.session(t) == nil || cb.location != "/wiki"+dest {
			t.Fatalf("direct relative callback=%s", cb.location)
		}
	}
	// The provider redirect URI also receives the deployment prefix once.
	login := serve(OIDCLoginHandler, "/api/oidc/login")
	u, err := url.Parse(login.location)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("redirect_uri"); got != "https://wiki.test/wiki/api/oidc/callback" {
		t.Fatalf("callback URI=%s", got)
	}
}
