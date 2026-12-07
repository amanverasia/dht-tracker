package main

import (
	"crypto/rand"
	"net/netip"
	"os"
	"strings"

	"github.com/amanverasia/dht-tracker/observatory/internal/bep42"
	"github.com/amanverasia/dht-tracker/observatory/internal/krpc"
)

// LoadIdentity returns the persisted node ID, generating (and saving) a new
// one when none exists or when it is not BEP 42-valid for publicIP.
func LoadIdentity(path string, publicIP netip.Addr) (krpc.ID, error) {
	if b, err := os.ReadFile(path); err == nil {
		if id, err := krpc.ParseHexID(strings.TrimSpace(string(b))); err == nil {
			if !publicIP.IsValid() || bep42.Valid(publicIP, id) {
				return id, nil
			}
		}
	}
	id := krpc.RandomID()
	if publicIP.IsValid() && publicIP.Unmap().Is4() {
		var err error
		if id, err = bep42.Generate(publicIP, rand.Reader); err != nil {
			return id, err
		}
	}
	return id, os.WriteFile(path, []byte(id.String()+"\n"), 0o600)
}
