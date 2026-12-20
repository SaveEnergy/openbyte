package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/saveenergy/openbyte/internal/api"
	"github.com/saveenergy/openbyte/internal/config"
)

// BenchmarkLoopbackUpload includes socket reads and the net/http protocol
// stacks. In-memory readers alone hide the cost of smaller read buffers.
func BenchmarkLoopbackUpload(b *testing.B) {
	for _, protocol := range []string{"http1", "h2"} {
		b.Run(protocol, func(b *testing.B) {
			cfg := config.DefaultConfig()
			router := api.NewRouter(cfg, nil)
			server := httptest.NewUnstartedServer(router.SetupRoutes())
			server.EnableHTTP2 = protocol == "h2"
			if server.EnableHTTP2 {
				server.Config.HTTP2 = speedtestHTTP2Config(cfg)
				server.StartTLS()
			} else {
				server.Start()
			}
			defer server.Close()
			client := server.Client()
			url := server.URL + "/api/v1/upload"
			body := make([]byte, 8<<20)
			rand.Read(body)
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					res, err := client.Post(url, "application/octet-stream", bytes.NewReader(body))
					if err != nil {
						b.Error(err)
						return
					}
					data, err := io.ReadAll(res.Body)
					res.Body.Close()
					var reply struct {
						Bytes int64 `json:"bytes"`
					}
					if err != nil || res.StatusCode != http.StatusOK || (res.ProtoMajor == 2) != server.EnableHTTP2 ||
						json.Unmarshal(data, &reply) != nil || reply.Bytes != int64(len(body)) {
						b.Errorf("unexpected upload response: %s %s %q (read error %v)", res.Proto, res.Status, data, err)
						return
					}
				}
			})
		})
	}
}
