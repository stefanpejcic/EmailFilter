// SPDX-License-Identifier: MIT

package webnet

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestWebNet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/dns" && r.URL.Query().Get("name") == "example.com":
			fmt.Fprint(w, `{"Status":0,"Answer":[{"type":5,"data":"alias."},{"type":15,"data":"20 mx2.example.com."},{"type":15,"data":"10 MX1.example.com."}]}`)
		case r.URL.Path == "/dns" && r.URL.Query().Get("name") == "nullmx.com":
			fmt.Fprint(w, `{"Status":0,"Answer":[{"type":15,"data":"0 ."}]}`)
		case r.URL.Path == "/dns":
			fmt.Fprint(w, `{"Status":3}`)
		case r.URL.Path == "/rdap/domain/example.com":
			fmt.Fprint(w, `{"events":[{"eventAction":"registration","eventDate":"1995-08-14T04:00:00Z"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	get := func(ctx context.Context, url, accept string) (int, []byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Accept", accept)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return resp.StatusCode, b, err
	}
	n := &Net{DoH: srv.URL + "/dns", RDAP: map[string]string{"com": srv.URL + "/rdap/"}, Get: get}
	ctx := context.Background()

	hosts, err := n.MX(ctx, "example.com")
	if err != nil || !slices.Equal(hosts, []string{"mx1.example.com", "mx2.example.com"}) {
		t.Fatalf("MX = %v, %v", hosts, err)
	}
	if hosts, err := n.MX(ctx, "nullmx.com"); err != nil || hosts != nil {
		t.Fatalf("null MX = %v, %v", hosts, err)
	}
	if hosts, err := n.MX(ctx, "nxdomain.com"); err != nil || hosts != nil {
		t.Fatalf("NXDOMAIN = %v, %v", hosts, err)
	}

	if d, ok := n.DomainAge(ctx, "mail.example.com"); !ok || d.Year() != 1995 {
		t.Fatalf("DomainAge = %v, %v", d, ok)
	}
	if _, ok := n.DomainAge(ctx, "example.rs"); ok {
		t.Fatal("a TLD without RDAP has an age")
	}
	if r := n.SMTP(ctx, hosts, "a@example.com"); r.Checked {
		t.Fatal("SMTP claims a result")
	}
}
