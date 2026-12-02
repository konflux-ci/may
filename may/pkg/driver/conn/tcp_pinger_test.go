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
	"errors"
	"net"
	"time"

	"github.com/konflux-ci/may/pkg/driver/conn/mocks"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
)

var _ = Describe("TCPPinger", func() {
	Context("Ping", func() {
		var dialer *mocks.MockDialer
		var netconn *mocks.MockConn

		BeforeEach(func() {
			ctrl := gomock.NewController(GinkgoT())

			dialer = mocks.NewMockDialer(ctrl)
			netconn = mocks.NewMockConn(ctrl)
		})

		DescribeTable("pings the address", func(ctx context.Context, ip, port string) {
			netconn.EXPECT().Close().
				Times(1).
				Return(nil)
			dialer.EXPECT().DialContext(gomock.Any(), gomock.Any(), gomock.Any()).
				Times(1).
				Return(netconn, nil)

			expectedAddress := net.JoinHostPort(ip, port)

			tp := NewTCPPinger(1 * time.Second)
			p := tp.(*tcpPinger)
			p.dialer = dialer
			Expect(p.Ping(ctx, ip, port)).To(Equal(expectedAddress))
		},
			Entry("127.0.0.1:22", "127.0.0.1", "22"),
			Entry("127.0.0.1", "127.0.0.1", ""),
			Entry("localhost:22", "localhost", "22"),
			Entry("localhost", "localhost", ""),
		)

		It("fails if Dial fails", func(ctx context.Context) {
			ip, port := "127.0.0.1", "22"
			expectedErr := errors.New("error dialing")
			expectedAddress := net.JoinHostPort(ip, port)

			netconn.EXPECT().Close().
				Times(0).
				Return(nil)
			dialer.EXPECT().DialContext(gomock.Any(), gomock.Any(), gomock.Any()).
				Times(1).
				Return(netconn, expectedErr)

			tp := NewTCPPinger(1 * time.Second)
			p := tp.(*tcpPinger)
			p.dialer = dialer
			addr, err := p.Ping(ctx, "127.0.0.1", "22")
			Expect(addr).To(Equal(expectedAddress))
			Expect(err).To(MatchError(expectedErr))
		})

		It("fails if connection Close fails", func(ctx context.Context) {
			ip, port := "127.0.0.1", "22"
			expectedErr := errors.New("error closing the connection")
			expectedAddress := net.JoinHostPort(ip, port)

			netconn.EXPECT().Close().
				Times(1).
				Return(expectedErr)
			dialer.EXPECT().DialContext(gomock.Any(), gomock.Any(), gomock.Any()).
				Times(1).
				Return(netconn, nil)

			tp := NewTCPPinger(1 * time.Second)
			p := tp.(*tcpPinger)
			p.dialer = dialer
			addr, err := p.Ping(ctx, "127.0.0.1", "22")
			Expect(addr).To(Equal(expectedAddress))
			Expect(err).To(MatchError(expectedErr))
		})
	})
})
