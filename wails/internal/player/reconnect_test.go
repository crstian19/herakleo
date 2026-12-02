//go:build unix

package player

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Regression: providers close live connections after a few minutes, and mpv
// quit with 0 and nothing on stderr, so the window vanished without a word.
// With the args Play builds, mpv must open the channel again. Runs only where
// mpv and ffmpeg are installed.
func TestMPVReopensCutLiveStream(t *testing.T) {
	mpv, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	ts := filepath.Join(dir, "live.ts")
	gen := exec.Command(ffmpeg, "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=160x120:rate=25",
		"-t", "4", "-c:v", "mpeg2video", "-f", "mpegts", ts)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot build a test stream: %v %s", err, out)
	}
	data, err := os.ReadFile(ts)
	if err != nil {
		t.Fatal(err)
	}
	// Serves about a second of video per request, then hangs up, like a
	// provider cutting a live connection.
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write(data[:len(data)/4])
	}))
	defer srv.Close()
	streamURL := srv.URL + "/live/user/pass/1.ts"
	list, err := writePlaylist(dir, "Herakleo · test", streamURL)
	if err != nil {
		t.Fatal(err)
	}
	args := known[0].args(launchFor("Herakleo · test", list, streamURL), Options{})
	// Headless; later options win over the --force-window in args.
	args = append(args, "--vo=null", "--ao=null", "--force-window=no", "--no-config")
	cmd := exec.Command(mpv, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.After(20 * time.Second)
	for requests.Load() < 3 {
		select {
		case err := <-done:
			t.Fatalf("mpv quit after %d request(s) (%v): a cut live stream must be reopened", requests.Load(), err)
		case <-deadline:
			_ = cmd.Process.Kill()
			t.Fatalf("only %d request(s) in 20s", requests.Load())
		case <-time.After(100 * time.Millisecond):
		}
	}
	_ = cmd.Process.Kill()
	if err := <-done; err == nil {
		t.Error("mpv was still meant to be playing when killed")
	}
}
