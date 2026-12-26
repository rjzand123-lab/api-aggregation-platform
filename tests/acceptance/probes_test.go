//go:build acceptance

package acceptance

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

// Only probe the disposable loopback cluster. Do not follow redirects.
func TestClusterProbes(t *testing.T) {
	if os.Getenv("AIAPIGO_SNAPSHOT_TEST") != "1" {
		t.Skip("requires the acceptance snapshot")
	}
	c := &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer c.CloseIdleConnections()
	var wg sync.WaitGroup
	for _, port := range []int{24101, 24102, 24104} {
		wg.Go(func() {
			for range 5 {
				for _, path := range []string{"healthz", "readyz"} {
					url := fmt.Sprintf("http://127.0.0.1:%d/%s", port, path)
					resp, err := c.Get(url)
					if err != nil {
						t.Error(err)
						return
					}
					n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 65537))
					resp.Body.Close()
					if err != nil || resp.StatusCode != http.StatusOK || n == 0 || n > 65536 {
						t.Errorf("%s status=%d body bytes=%d err=%v", url, resp.StatusCode, n, err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
}
