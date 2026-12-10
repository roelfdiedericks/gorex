//go:build android

package main

import "gorex/internal/remote"

// devicePublicKey is the public half of the key GoRex logs in to hosts
// with on this phone, as a line of authorized_keys; "" when there is none.
func devicePublicKey() string {
	_, pub, err := remote.DeviceKey()
	if err != nil {
		return ""
	}
	return pub
}
