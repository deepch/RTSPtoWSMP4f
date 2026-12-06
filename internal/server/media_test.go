package server

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
)

// fixture is a short clip split into whole frames, as the relay delivers
// them: video track 0, audio track 1.
type fixture struct {
	codecs  []av.CodecData
	packets []av.Packet // interleaved by time
}

// loadVideo reads an Annex B file with one AUD per frame (25 fps).
func loadVideo(t testing.TB, file string, h265 bool) (av.CodecData, []av.Packet) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	nalus, _ := h264parser.SplitNALUs(raw)
	var params [3][]byte
	var pkts []av.Packet
	var au [][]byte
	key := false
	flush := func() {
		if len(au) == 0 {
			return
		}
		var b []byte
		for _, n := range au {
			b = append(b, 0, 0, 0, 1)
			b = append(b, n...)
		}
		pkts = append(pkts, av.Packet{IsKeyFrame: key, Data: b, Time: time.Duration(len(pkts)) * 40 * time.Millisecond, Duration: 40 * time.Millisecond})
		au, key = nil, false
	}
	for _, n := range nalus {
		if h265 {
			switch typ := (n[0] >> 1) & 0x3f; {
			case typ == h265parser.NAL_UNIT_ACCESS_UNIT_DELIMITER:
				flush()
			case typ >= 32 && typ <= 34:
				params[typ-32] = n
			case typ < 32:
				key = key || (typ >= 16 && typ <= 21)
				au = append(au, n)
			}
			continue
		}
		switch typ := n[0] & 0x1f; typ {
		case 9:
			flush()
		case 7:
			params[0] = n
		case 8:
			params[1] = n
		case 1, 5:
			key = key || typ == 5
			au = append(au, n)
		}
	}
	flush()
	var cd av.CodecData
	if h265 {
		cd, err = h265parser.NewCodecDataFromVPSAndSPSAndPPS(params[0], params[1], params[2])
	} else {
		cd, err = h264parser.NewCodecDataFromSPSAndPPS(params[0], params[1])
	}
	if err != nil {
		t.Fatal(err)
	}
	return cd, pkts
}

func loadAAC(t testing.TB) (av.CodecData, []av.Packet) {
	t.Helper()
	raw, err := os.ReadFile("testdata/test.aac")
	if err != nil {
		t.Fatal(err)
	}
	var cd aacparser.CodecData
	var pkts []av.Packet
	samples := 0
	for len(raw) > 0 {
		cfg, hdr, flen, n, err := aacparser.ParseADTSHeader(raw)
		if err != nil {
			t.Fatal(err)
		}
		if cd.ConfigBytes == nil {
			if cd, err = aacparser.NewCodecDataFromMPEG4AudioConfig(cfg); err != nil {
				t.Fatal(err)
			}
		}
		pkts = append(pkts, av.Packet{Idx: 1, Data: raw[hdr:flen], Time: time.Duration(samples) * time.Second / time.Duration(cd.SampleRate())})
		samples += n
		raw = raw[flen:]
	}
	return cd, pkts
}

func loadFixture(t testing.TB, h265 bool) fixture {
	file := "test.h264"
	if h265 {
		file = "test.h265"
	}
	v, vp := loadVideo(t, file, h265)
	a, ap := loadAAC(t)
	f := fixture{codecs: []av.CodecData{v, a}}
	for len(vp) > 0 || len(ap) > 0 {
		if len(ap) > 0 && (len(vp) == 0 || ap[0].Time < vp[0].Time) {
			f.packets, ap = append(f.packets, ap[0]), ap[1:]
		} else {
			f.packets, vp = append(f.packets, vp[0]), vp[1:]
		}
	}
	return f
}

// fakeViewer hands out packets from a channel.
type fakeViewer struct {
	ch     chan av.Packet
	once   sync.Once
	closed chan struct{}

	mu     sync.Mutex
	codecs []av.CodecData
	gen    uint64
}

func newViewer(codecs []av.CodecData) *fakeViewer {
	return &fakeViewer{ch: make(chan av.Packet, 512), closed: make(chan struct{}), codecs: codecs}
}
func (v *fakeViewer) Packets() <-chan av.Packet { return v.ch }
func (v *fakeViewer) Close()                    { v.once.Do(func() { close(v.closed) }) }
func (v *fakeViewer) Codecs() ([]av.CodecData, uint64) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.codecs, v.gen
}
func (v *fakeViewer) set(c []av.CodecData) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.codecs = c
	v.gen++
}

// recorder is a fake Conn.
type recorder struct {
	mu   sync.Mutex
	msgs [][]byte
	err  error
}

func (r *recorder) Write(_ context.Context, msg []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.msgs = append(r.msgs, bytes.Clone(msg))
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.msgs)
}

func TestTracks(t *testing.T) {
	f := loadFixture(t, false)
	h265 := loadFixture(t, true).codecs[0]
	v, a := f.codecs[0], f.codecs[1]
	opus := codec.NewOpusCodecData(48000, av.CH_STEREO)
	for _, tc := range []struct {
		name   string
		codecs []av.CodecData
		keep   []int
		mime   string
	}{
		{"h264+aac", []av.CodecData{v, a}, []int{0, 1}, v.(h264parser.CodecData).Tag() + ",mp4a.40.2"},
		{"h265", []av.CodecData{h265}, []int{0}, "hvc1.1.6.L"},
		{"g711 dropped", []av.CodecData{v, codec.NewPCMAlawCodecData()}, []int{0}, "avc1."},
		{"opus", []av.CodecData{v, opus}, []int{0, 1}, ",opus"},
		{"first audio only", []av.CodecData{a, v, opus}, []int{0, 1}, "mp4a.40.2,avc1."},
		{"audio only", []av.CodecData{a}, nil, ""},
		{"nil codec", []av.CodecData{nil, v}, []int{1}, "avc1."},
	} {
		keep, out, mime := Tracks(tc.codecs)
		if len(keep) != len(tc.keep) || len(out) != len(keep) || !strings.Contains(mime, tc.mime) {
			t.Errorf("%s: keep %v, mime %q", tc.name, keep, mime)
			continue
		}
		for i := range keep {
			if keep[i] != tc.keep[i] {
				t.Errorf("%s: keep %v, want %v", tc.name, keep, tc.keep)
			}
		}
	}
}

// serve runs Serve over the fixture and returns the messages.
func serve(t *testing.T, f fixture, packets []av.Packet) ([][]byte, error) {
	t.Helper()
	v := newViewer(f.codecs)
	for _, p := range packets {
		v.ch <- p
	}
	rec := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- Serve(ctx, rec, v, f.codecs, 200*time.Millisecond, nil) }()
	err := <-errc
	return rec.msgs, err
}

// probe checks with ffprobe and ffmpeg that the stream decodes.
func probe(t *testing.T, msgs [][]byte, want ...string) {
	t.Helper()
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	name := filepath.Join(t.TempDir(), "out.mp4")
	if err := os.WriteFile(name, bytes.Join(msgs[1:], nil), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name,codec_tag_string", "-of", "csv=p=0", name).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe: %v\n%s", err, out)
	}
	for _, w := range want {
		if !strings.Contains(string(out), w) {
			t.Errorf("ffprobe: no %q in\n%s", w, out)
		}
	}
	dec, err := exec.Command("ffmpeg", "-v", "error", "-i", name, "-f", "null", "-").CombinedOutput()
	if err != nil || len(bytes.TrimSpace(dec)) > 0 {
		t.Fatalf("decode: %v\n%s", err, dec)
	}
}

func TestServeH264AAC(t *testing.T) {
	f := loadFixture(t, false)
	msgs, err := serve(t, f, f.packets)
	if !errors.Is(err, ErrNoPackets) {
		t.Fatalf("Serve = %v", err)
	}
	if len(msgs) < 3 || msgs[0][0] != MsgCodecs || !strings.HasPrefix(string(msgs[0][1:]), "avc1.") {
		t.Fatalf("first message %q", msgs[0])
	}
	if string(msgs[1][4:8]) != "ftyp" {
		t.Fatalf("second message is not an init segment: %q", msgs[1][:8])
	}
	// one fragment per video frame, the newest is kept back
	if frags := len(msgs) - 2; frags != 11 {
		t.Errorf("%d fragments, want 11", frags)
	}
	probe(t, msgs, "h264,avc1", "aac,mp4a")
}

func TestServeH265(t *testing.T) {
	f := loadFixture(t, true)
	msgs, _ := serve(t, f, f.packets)
	if len(msgs) < 3 || !strings.HasPrefix(string(msgs[0][1:]), "hvc1.") {
		t.Fatalf("first message %q", msgs[0])
	}
	probe(t, msgs, "hevc,hvc1", "aac,mp4a")
}

func TestServeStartsAtKeyFrame(t *testing.T) {
	f := loadFixture(t, false)
	// drop everything before the second key frame's predecessor
	var pkts []av.Packet
	keys := 0
	for _, p := range f.packets {
		if p.Idx == 0 && p.IsKeyFrame {
			keys++
		}
		if keys == 1 && p.Idx == 0 && !p.IsKeyFrame && len(pkts) == 0 {
			pkts = append(pkts, p) // a P frame first
			continue
		}
		if len(pkts) > 0 {
			pkts = append(pkts, p)
		}
	}
	msgs, _ := serve(t, f, pkts)
	if len(msgs) < 3 {
		t.Fatalf("%d messages", len(msgs))
	}
	probe(t, msgs, "h264,avc1")
}

func TestServeCodecChange(t *testing.T) {
	f := loadFixture(t, false)
	h265 := loadFixture(t, true).codecs[0]
	v := newViewer(f.codecs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := &recorder{}
	errc := make(chan error, 1)
	go func() { errc <- Serve(ctx, rec, v, f.codecs, time.Second, nil) }()

	// a reconnect with the same codecs goes on
	v.set([]av.CodecData{f.codecs[0], f.codecs[1]})
	for _, p := range f.packets[:10] {
		v.ch <- p
	}
	select {
	case err := <-errc:
		t.Fatalf("Serve ended after a reconnect with the same codecs: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	// a different codec ends the session
	v.set([]av.CodecData{h265, f.codecs[1]})
	v.ch <- f.packets[10]
	if err := <-errc; !errors.Is(err, ErrCodecsChanged) {
		t.Fatalf("Serve = %v, want ErrCodecsChanged", err)
	}
	select {
	case <-v.closed:
	default:
		t.Fatal("viewer not closed")
	}
}

func TestServeNoVideo(t *testing.T) {
	f := loadFixture(t, false)
	v := newViewer(nil)
	err := Serve(context.Background(), &recorder{}, v, f.codecs[1:], time.Second, nil)
	if !errors.Is(err, ErrNoTracks) {
		t.Fatalf("Serve = %v", err)
	}
}

func TestServeStopsOnWriteError(t *testing.T) {
	f := loadFixture(t, false)
	v := newViewer(f.codecs)
	rec := &recorder{err: errors.New("broken pipe")}
	if err := Serve(context.Background(), rec, v, f.codecs, time.Second, nil); err == nil || !strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("Serve = %v", err)
	}
}

func TestServeStopsOnShutdown(t *testing.T) {
	f := loadFixture(t, false)
	v := newViewer(f.codecs)
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- Serve(ctx, &recorder{}, v, f.codecs, time.Minute, nil) }()
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve = %v", err)
	}
}

func TestServeDropsTimeGoingBack(t *testing.T) {
	f := loadFixture(t, false)
	pkts := append([]av.Packet(nil), f.packets...)
	// a duplicate of an earlier frame in the middle
	pkts = append(pkts[:15:15], append([]av.Packet{pkts[3]}, pkts[15:]...)...)
	msgs, _ := serve(t, f, pkts)
	probe(t, msgs, "h264,avc1")
}
