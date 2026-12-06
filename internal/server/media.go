package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/deepch/vdk/av"
	"github.com/deepch/vdk/codec/aacparser"
	"github.com/deepch/vdk/codec/h264parser"
	"github.com/deepch/vdk/codec/h265parser"
	"github.com/deepch/vdk/codec/opusparser"
	"github.com/deepch/vdk/format/fmp4"
)

// Errors that end a viewer session.
var (
	// ErrNoTracks means the stream has no video codec MSE can play.
	ErrNoTracks = errors.New("no playable video track: need H.264 or H.265")
	// ErrNoPackets means a viewer received nothing for too long.
	ErrNoPackets = errors.New("no packets for the viewer")
	// ErrCodecsChanged means the camera now sends different codecs; the
	// player has to start over with a new init segment.
	ErrCodecsChanged = errors.New("stream codecs changed")
)

// MsgCodecs is the first byte of the first WebSocket message. The rest is
// the codecs parameter of the MIME type, e.g. "avc1.64001F,mp4a.40.2".
const MsgCodecs = 9

// Playable returns the codec in the form the fMP4 muxer writes for MSE,
// or nil. G.711 and other audio is dropped and the video plays without it.
func Playable(c av.CodecData) av.CodecData {
	switch c := c.(type) {
	case h264parser.CodecData, h265parser.CodecData, aacparser.CodecData, *opusparser.CodecData:
		return c
	case av.AudioCodecData:
		if c.Type() == av.OPUS {
			return opusparser.NewCodecData(c.ChannelLayout().Count())
		}
	}
	return nil
}

// Tracks picks the codecs a browser can play: the first video track and
// the first playable audio track. It returns their indexes in codecs, the
// codecs to give the muxer and the MIME codecs parameter.
func Tracks(codecs []av.CodecData) (keep []int, out []av.CodecData, mime string) {
	var tags []string
	audio, video := false, false
	for i, c := range codecs {
		if c == nil {
			continue
		}
		if c = Playable(c); c == nil {
			continue
		}
		if c.Type().IsAudio() {
			if audio {
				continue
			}
			audio = true
		} else {
			if video {
				continue
			}
			video = true
		}
		keep = append(keep, i)
		out = append(out, c)
		tags = append(tags, tag(c))
	}
	if !video {
		return nil, nil, ""
	}
	return keep, out, strings.Join(tags, ",")
}

func tag(c av.CodecData) string {
	if _, ok := c.(*opusparser.CodecData); ok {
		return "opus"
	}
	if t, ok := c.(interface{ Tag() string }); ok {
		return t.Tag()
	}
	return ""
}

// Conn is the browser side: one binary WebSocket message per call.
type Conn interface {
	Write(ctx context.Context, msg []byte) error
}

// Viewer is the stream side of a session: the packets to send.
type Viewer interface {
	Packets() <-chan av.Packet
	Close()
}

// codecViewer also reports the stream's current codecs and a generation
// that changes with them (relay.Viewer does).
type codecViewer interface {
	Codecs() ([]av.CodecData, uint64)
}

// Stats counts what a session sent.
type Stats struct {
	Bytes     int64
	Fragments int64
}

// Serve sends the codecs message, the init segment and then one fMP4
// fragment per video frame until the browser leaves, the source stays
// silent, the codecs change or ctx ends. It always closes the viewer.
func Serve(ctx context.Context, conn Conn, v Viewer, codecs []av.CodecData, timeout time.Duration, st *Stats) error {
	defer v.Close()
	if st == nil {
		st = &Stats{}
	}
	keep, sub, mime := Tracks(codecs)
	if len(keep) == 0 {
		return ErrNoTracks
	}
	idx := map[int8]int8{} // source track -> fMP4 track
	videoIdx := int8(-1)
	for n, i := range keep {
		idx[int8(i)] = int8(n)
		if sub[n].Type().IsVideo() {
			videoIdx = int8(i)
		}
	}
	frag, err := fmp4.NewMovie(sub)
	if err != nil {
		return fmt.Errorf("fmp4: %w", err)
	}
	send := func(b []byte) error {
		if err := conn.Write(ctx, b); err != nil {
			return err
		}
		st.Bytes += int64(len(b))
		return nil
	}
	if err := send(append([]byte{MsgCodecs}, mime...)); err != nil {
		return err
	}
	_, _, init := frag.MovieHeader()
	if err := send(init); err != nil {
		return err
	}

	cv, _ := v.(codecViewer)
	var gen uint64
	if cv != nil {
		_, gen = cv.Codecs()
	}
	var (
		started   bool
		base      time.Duration // source time of the first key frame
		haveVideo bool
		last      = map[int8]time.Duration{}
	)
	silence := time.NewTimer(timeout)
	defer silence.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-silence.C:
			return ErrNoPackets
		case pkt := <-v.Packets():
			silence.Reset(timeout)
			if cv != nil {
				if now, g := cv.Codecs(); g != gen && now != nil {
					// A reconnect sets the codecs again; only a real
					// change needs a new init segment.
					if !sameCodecs(codecs, now) {
						return ErrCodecsChanged
					}
					gen = g
				}
			}
			n, ok := idx[pkt.Idx]
			if !ok {
				continue
			}
			if !started {
				// MSE needs a key frame first; audio before it is dropped.
				if pkt.Idx != videoIdx || !pkt.IsKeyFrame {
					continue
				}
				started, base = true, pkt.Time
			}
			pkt.Time -= base
			// Timestamps must increase per track or the fragment
			// durations underflow.
			if t, seen := last[pkt.Idx]; pkt.Time < 0 || (seen && pkt.Time <= t) {
				continue
			}
			last[pkt.Idx] = pkt.Time
			pkt.Idx = n
			if err := frag.WritePacket(pkt); err != nil {
				return fmt.Errorf("fmp4: %w", err)
			}
			if sub[n].Type().IsAudio() {
				continue
			}
			// The fragmenter keeps the newest packet back to learn the
			// previous one's duration, so this flushes the frame before.
			if haveVideo {
				f, err := frag.Fragment()
				if err != nil {
					return fmt.Errorf("fmp4: %w", err)
				}
				if len(f.Bytes) > 0 {
					if err := send(f.Bytes); err != nil {
						return err
					}
					st.Fragments++
				}
			}
			haveVideo = true
		}
	}
}

// sameCodecs reports whether a reconnected camera sends the same tracks
// with the same parameter sets.
func sameCodecs(a, b []av.CodecData) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] == nil || b[i] == nil || a[i].Type() != b[i].Type() {
			return false
		}
		switch x := a[i].(type) {
		case h264parser.CodecData:
			if !bytes.Equal(x.AVCDecoderConfRecordBytes(), b[i].(h264parser.CodecData).AVCDecoderConfRecordBytes()) {
				return false
			}
		case h265parser.CodecData:
			if !bytes.Equal(x.AVCDecoderConfRecordBytes(), b[i].(h265parser.CodecData).AVCDecoderConfRecordBytes()) {
				return false
			}
		case aacparser.CodecData:
			if !bytes.Equal(x.MPEG4AudioConfigBytes(), b[i].(aacparser.CodecData).MPEG4AudioConfigBytes()) {
				return false
			}
		}
	}
	return true
}
