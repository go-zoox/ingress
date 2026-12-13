package service

import (
	"errors"
	"net"
	"testing"
)

func TestCheckDNS(t *testing.T) {
	// RFC 2606 / RFC 6761: names under .invalid must not resolve in the public DNS.
	s1 := &Service{
		Name: "nonexistent.invalid",
	}
	_, err := s1.CheckDNS()
	if err == nil {
		t.Fatal("expected DNS lookup to fail for nonexistent.invalid")
	}
	if !IsNotFound(err) {
		t.Fatalf("expected a name-not-found lookup error, got %T: %v", err, err)
	}

	s2 := &Service{
		Name: "example.com",
	}
	_, err = s2.CheckDNS()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIsNotFound(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"nxdomain", &net.DNSError{Err: "no such host", Name: "missing.invalid", IsNotFound: true}, true},
		{"timeout", &net.DNSError{Err: "i/o timeout", Name: "flaky.example", IsTimeout: true}, false},
		{"wrapped nxdomain", &net.OpError{Op: "lookup", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}, true},
		{"other error", errors.New("boom"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNotFound(tc.err); got != tc.want {
				t.Fatalf("IsNotFound(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
