// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// endpoint_host.go — the host fact of a failed provider call (notifications
// spec §7.4 facts.host, §13.2 {host}, §13.7): the host name of the
// endpoint only, never its port and never a user name or password the
// address carries (https://user:secret@p.example:8443/v1 → p.example).
package common

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
)

// endpointHostMax is the contract bound of facts.host (LLMError.yaml).
const endpointHostMax = 253

// EndpointHost returns the host name of an endpoint address, or "" when the
// address holds none. An address without a scheme is read as a host with an
// optional port and path ("p.example:8443/v1").
func EndpointHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "//" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return boundedHost(u.Hostname())
}

// hostedError adds the endpoint host to an error that does not carry it, such
// as a connection that dropped while the reply was streaming. Its text is the
// text of the error it holds.
type hostedError struct {
	err  error
	host string
}

func (e *hostedError) Error() string { return e.err.Error() }
func (e *hostedError) Unwrap() error { return e.err }

// WithEndpointHost returns err with the host name of the endpoint address
// attached for FailureHost. A nil error, a cancel or time limit of the caller
// and an address without a host name come back unchanged.
func WithEndpointHost(err error, address string) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	host := EndpointHost(address)
	if host == "" {
		return err
	}
	return &hostedError{err: err, host: host}
}

// FailureHost returns the host name of the endpoint a failed call went to:
// the Host a *ProviderError captured, else the host WithEndpointHost attached,
// else the address of a *url.Error
// (the shape net/http gives a transport failure such as a refused
// connection), else the name a *net.DNSError could not resolve. "" when the
// error carries none of these.
func FailureHost(err error) string {
	if err == nil {
		return ""
	}
	var pe *ProviderError
	if errors.As(err, &pe) && pe != nil && pe.Host != "" {
		return boundedHost(pe.Host)
	}
	var he *hostedError
	if errors.As(err, &he) && he != nil {
		return he.host
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue != nil {
		if h := EndpointHost(ue.URL); h != "" {
			return h
		}
	}
	var de *net.DNSError
	if errors.As(err, &de) && de != nil {
		return boundedHost(strings.TrimSuffix(de.Name, "."))
	}
	return ""
}

// boundedHost drops a host name that cannot be one (too long for the
// contract, or holding a space or an "@"), so a malformed address never
// fills the {host} slot.
func boundedHost(h string) string {
	if h == "" || len(h) > endpointHostMax || strings.ContainsAny(h, " @/\t\n") {
		return ""
	}
	return h
}
