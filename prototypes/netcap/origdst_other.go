//go:build !linux

package netcap

import "net"

func originalDst(c net.Conn) string { return "" }
