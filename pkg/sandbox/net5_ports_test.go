package sandbox

import (
	"net/http"
	"testing"
)

func TestNet5P1MarkedTokenWebPortsReach(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-p1-marked")
	status, _ := net5AHTTP(t, p.Addr(), "net5-p1-marked", "http://refused.invalid/")
	if status != http.StatusBadGateway {
		t.Errorf("P1 web port: http default: status = %d, want 502", status)
	}
	status, _ = net5AHTTP(t, p.Addr(), "net5-p1-marked", "http://refused.invalid:80/")
	if status != http.StatusBadGateway {
		t.Errorf("P1 web port: http port 80: status = %d, want 502", status)
	}
	status = net5ARawProxyRequestStatus(t, p.Addr(), "net5-p1-marked", "GET https://refused.invalid/", "refused.invalid")
	if status != http.StatusBadGateway {
		t.Errorf("P1 web port: https default: status = %d, want 502", status)
	}
	status = net5ARawConnect(t, p.Addr(), "net5-p1-marked", "refused.invalid:443")
	if status != http.StatusBadGateway {
		t.Errorf("P1 web port: CONNECT 443: status = %d, want 502", status)
	}
	if got := capture.countEvent("egress_denied"); got != 0 {
		t.Errorf("P1 web port: egress_denied = %d, want 0", got)
	}
	if got := capture.countEvent("egress_upstream_error"); got < 4 {
		t.Errorf("P1 web port: egress_upstream_error = %d, want at least 4", got)
	}
}

func TestNet5P2MarkedTokenOtherPortsRefused(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-p2-http")
	status, _ := net5AHTTP(t, p.Addr(), "net5-p2-http", "http://refused.invalid:8080/")
	net5ACheckRefused(t, "P2 port check: http port 8080", capture, status, net5ReasonNotListed)

	p2, cap2 := net5ANewProxy(t, nil)
	p2.GrantRunOutside("net5-p2-connect22")
	status = net5ARawConnect(t, p2.Addr(), "net5-p2-connect22", "refused.invalid:22")
	net5ACheckRefused(t, "P2 port check: CONNECT port 22", cap2, status, net5ReasonNotListed)

	p3, cap3 := net5ANewProxy(t, nil)
	p3.GrantRunOutside("net5-p2-connect53")
	status = net5ARawConnect(t, p3.Addr(), "net5-p2-connect53", "refused.invalid:53")
	net5ACheckRefused(t, "P2 port check: CONNECT port 53", cap3, status, net5ReasonNotListed)
}

func TestNet5P3MarkedTokenNamedHostHighPortsReach(t *testing.T) {
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-p3-marked")
	p.GrantRunHosts("net5-p3-marked", []string{"refused.invalid"})
	status, _ := net5AHTTP(t, p.Addr(), "net5-p3-marked", "http://refused.invalid:8080/")
	if status != http.StatusBadGateway {
		t.Errorf("P3 named high port: http port 8080: status = %d, want 502", status)
	}
	status = net5ARawConnect(t, p.Addr(), "net5-p3-marked", "refused.invalid:22")
	if status != http.StatusBadGateway {
		t.Errorf("P3 named high port: CONNECT port 22: status = %d, want 502", status)
	}
	if got := capture.countEvent("egress_denied"); got != 0 {
		t.Errorf("P3 named high port: egress_denied = %d, want 0", got)
	}
	if got := capture.countEvent("egress_upstream_error"); got < 2 {
		t.Errorf("P3 named high port: egress_upstream_error = %d, want at least 2", got)
	}
}

func TestNet5P4ListedHostHighPortReaches(t *testing.T) {
	p, capture := net5ANewProxy(t, []string{"refused.invalid"})
	status, _ := net5AHTTP(t, p.Addr(), "", "http://refused.invalid:8080/")
	if status != http.StatusBadGateway {
		t.Errorf("P4 listed high port: http port 8080: status = %d, want 502", status)
	}
	if got := capture.countEvent("egress_denied"); got != 0 {
		t.Errorf("P4 listed high port: egress_denied = %d, want 0", got)
	}
	if got := capture.countEvent("egress_upstream_error"); got != 1 {
		t.Errorf("P4 listed high port: egress_upstream_error = %d, want 1", got)
	}
}

func TestNet5P5InternalAddressPort80Refused(t *testing.T) {
	srv, bound := net5AStartServerOnPort(t, "127.0.0.2", 80)
	srvName, nameBound := net5AStartServerOnPort(t, "127.0.0.1", 80)
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-p5-address")
	status, _ := net5AHTTP(t, p.Addr(), "net5-p5-address", "http://127.0.0.2:80/")
	net5ACheckRefused(t, "P5 internal port 80 address", capture, status, net5ReasonInternal)

	p2, cap2 := net5ANewProxy(t, nil)
	p2.GrantRunOutside("net5-p5-name")
	status, _ = net5AHTTP(t, p2.Addr(), "net5-p5-name", "http://localhost:80/")
	net5ACheckRefused(t, "P5 internal port 80 name", cap2, status, net5ReasonInternal)

	if bound && srv.hits.Load() != 0 {
		t.Errorf("P5 internal port 80 address server hits = %d, want 0", srv.hits.Load())
	}
	if nameBound && srvName.hits.Load() != 0 {
		t.Errorf("P5 internal port 80 name server hits = %d, want 0", srvName.hits.Load())
	}
}

func TestNet5P6InternalAddressHighPortRefused(t *testing.T) {
	srv := net5AStartServer(t, "127.0.0.2")
	p, capture := net5ANewProxy(t, nil)
	p.GrantRunOutside("net5-p6-marked")
	status, _ := net5AHTTP(t, p.Addr(), "net5-p6-marked", srv.baseURL)
	net5ACheckRefused(t, "P6 high port ordinary reason", capture, status, net5ReasonNotListed)
	if srv.hits.Load() != 0 {
		t.Errorf("P6 high port server hits = %d, want 0", srv.hits.Load())
	}
}

func TestNet5P7ConnectInvalidPortRefused(t *testing.T) {
	// Go's HTTP parser rejects letters in an authority-form CONNECT target,
	// so the abc port is carried in the Host header with a path-form target.
	cases := []struct {
		label  string
		target string
		host   string
		token  string
	}{
		{label: "CONNECT port 0", target: "refused.invalid:0", host: "refused.invalid:0", token: "net5-p7-zero"},
		{label: "CONNECT port 99999", target: "refused.invalid:99999", host: "refused.invalid:99999", token: "net5-p7-high"},
		{label: "CONNECT port abc", target: "/", host: "refused.invalid:abc", token: "net5-p7-abc"},
	}
	for _, tc := range cases {
		p, capture := net5ANewProxy(t, nil)
		p.GrantRunOutside(tc.token)
		status := net5ARawProxyRequestStatus(t, p.Addr(), tc.token, "CONNECT "+tc.target, tc.host)
		net5ACheckRefused(t, "P7 parse: "+tc.label, capture, status, net5ReasonNotListed)
	}
}
