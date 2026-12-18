package kafka

import (
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"
)

type recordHeaders struct{ record *kgo.Record }

func (h recordHeaders) Get(key string) string {
	for _, header := range h.record.Headers {
		if strings.EqualFold(header.Key, key) {
			return string(header.Value)
		}
	}
	return ""
}

func (h recordHeaders) Set(key, value string) {
	for index, header := range h.record.Headers {
		if strings.EqualFold(header.Key, key) {
			h.record.Headers[index].Value = []byte(value)
			return
		}
	}
	h.record.Headers = append(h.record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (h recordHeaders) Keys() []string {
	keys := make([]string, 0, len(h.record.Headers))
	for _, header := range h.record.Headers {
		keys = append(keys, header.Key)
	}
	return keys
}
