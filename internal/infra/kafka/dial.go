package kafka

import (
	"context"
	"net"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

func DialOverride(advertised, reachable string) kgo.Opt {
	dialer := net.Dialer{Timeout: 10 * time.Second}
	return kgo.Dialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == advertised {
			addr = reachable
		}
		return dialer.DialContext(ctx, network, addr)
	})
}
