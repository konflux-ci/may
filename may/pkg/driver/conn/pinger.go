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
)

const (
	tcp = "tcp"
)

type Pinger interface {
	Ping(ctx context.Context, ip, port string) (string, error)
}

type Dialer interface {
	DialContext(ctx context.Context, protocol string, ip string) (net.Conn, error)
}

type TCPPinger struct {
	Dialer Dialer
}

func (p *TCPPinger) Ping(ctx context.Context, ip, port string) (string, error) {
	addr := net.JoinHostPort(ip, port)
	conn, err := p.Dialer.DialContext(ctx, tcp, addr)
	if err != nil {
		return addr, err
	}
	return addr, conn.Close()
}
