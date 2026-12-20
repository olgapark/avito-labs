package push

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/metadata"
)

func retryAfter(values ...metadata.MD) *time.Duration {
	for _, md := range values {
		for _, header := range md.Get("retry-after") {
			value := strings.TrimSpace(header)
			if seconds, err := strconv.ParseUint(value, 10, 64); err == nil && seconds <= uint64(math.MaxInt64/time.Second) {
				return new(time.Duration(seconds) * time.Second)
			}
			if at, err := http.ParseTime(value); err == nil {
				return new(max(time.Until(at), 0))
			}
		}
	}
	return nil
}
