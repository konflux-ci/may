/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package conn

import (
	"context"
	"net"
	"time"
)

const (
	tcp = "tcp"
)

// Dialer is used to configure the Dialing logic used by the TCPPinger
type Dialer interface {
	DialContext(ctx context.Context, protocol string, address string) (net.Conn, error)
}

func NewTCPPinger(timeout time.Duration) Pinger {
	return &tcpPinger{
		dialer: &net.Dialer{Timeout: timeout},
	}
}

// tcpPinger implements the Pinger interface to TCP ping a Host by address and port.
type tcpPinger struct {
	dialer Dialer
}

// Ping TCP pings the Host by address and port.
func (p *tcpPinger) Ping(ctx context.Context, host, port string) (string, error) {
	addr := net.JoinHostPort(host, port)
	conn, err := p.dialer.DialContext(ctx, tcp, addr)
	if err != nil {
		return addr, err
	}
	return addr, conn.Close()
}
