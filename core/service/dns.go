package service

import (
	"errors"
	"fmt"
	"net"
)

func (s *Service) CheckDNS() (ips []string, err error) {
	if s.Name == "" {
		return nil, fmt.Errorf("service name is required")
	}

	// client := dns.NewClient()

	// ips, err = client.LookUp(name)
	// if err != nil {
	// 	// Not Found
	// 	if err.Error() == "failed to query with code: 3" {
	// 		return nil, fmt.Errorf("service %s not found", name)
	// 	}

	// 	return nil, err
	// }

	// if len(ips) == 0 {
	// 	return nil, fmt.Errorf("service %s not found with 0 ips", name)
	// }

	return net.LookupHost(s.Name)
}

// IsNotFound reports whether err means the service name does not exist
// (NXDOMAIN) as opposed to a transient resolver failure (timeout, SERVFAIL,
// no DNS server reachable, ...).
//
// The distinction drives the HTTP status of a failed lookup: a name that
// never existed is a routing/not-found error (404), while a name that exists
// but cannot be resolved right now is a service availability error (503).
func IsNotFound(err error) bool {
	if err == nil {
		return false
	}

	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsNotFound
	}

	return false
}
