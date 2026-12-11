package camera

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
)

// Creality K2 cameras speak WebRTC only: the offer goes to
// http://<printer>:8000/call/webrtc_local as base64 of {"type","sdp"} JSON, and
// the answer comes back the same way. The video is H.264; the farm hands it to
// ffmpeg like the RTSP cameras. (Protocol as found by go2rtc, issue 1600.)

// crealityURL is the WebRTC signalling address of a Creality camera.
func crealityURL(host string) string { return fmt.Sprintf("http://%s:8000/call/webrtc_local", host) }

// crealityH264 receives the camera's video and writes it to w as an H.264
// Annex B stream, starting at the first key frame, until ctx ends or w fails.
func crealityH264(ctx context.Context, endpoint string, w io.Writer) error {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterDefaultCodecs(); err != nil {
		return err
	}
	api := webrtc.NewAPI(webrtc.WithMediaEngine(me))
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return err
	}
	defer pc.Close()
	if _, err := pc.AddTransceiverFromKind(webrtc.RTPCodecTypeVideo,
		webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionRecvonly}); err != nil {
		return err
	}
	tracks := make(chan *webrtc.TrackRemote, 1)
	pc.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		select {
		case tracks <- t:
		default:
		}
	})

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	select {
	case <-gathered:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	answer, err := crealitySignal(ctx, endpoint, pc.LocalDescription().SDP)
	if err != nil {
		return err
	}
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		return fmt.Errorf("camera: %v", err)
	}

	var track *webrtc.TrackRemote
	select {
	case track = <-tracks:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("camera: the printer sent no video")
	}
	if !strings.EqualFold(track.Codec().MimeType, webrtc.MimeTypeH264) {
		return fmt.Errorf("camera: unsupported video %s", track.Codec().MimeType)
	}

	// Ask for a key frame now and then, so a picture comes soon.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			_ = pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(track.SSRC())}})
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	go func() {
		<-ctx.Done()
		pc.Close()
	}()

	var depack codecs.H264Packet
	started := false
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("camera: %v", err)
		}
		nals, err := depack.Unmarshal(pkt.Payload)
		if err != nil || len(nals) == 0 {
			continue
		}
		if !started {
			if !hasKeyNAL(nals) {
				continue
			}
			started = true
		}
		if _, err := w.Write(nals); err != nil {
			return nil // the reader went away
		}
	}
}

// hasKeyNAL tells whether Annex B data holds an SPS or an IDR slice.
func hasKeyNAL(b []byte) bool {
	for i := 0; i+3 < len(b); i++ {
		if b[i] == 0 && b[i+1] == 0 && b[i+2] == 1 {
			switch b[i+3] & 0x1F {
			case 5, 7:
				return true
			}
		}
	}
	return false
}

// crealitySignal posts the offer and returns the camera's answer, made
// readable for pion.
func crealitySignal(ctx context.Context, endpoint, offer string) (string, error) {
	b, _ := json.Marshal(map[string]string{"type": "offer", "sdp": offer})
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, endpoint,
		strings.NewReader(base64.StdEncoding.EncodeToString(b)))
	req.Header.Set("Content-Type", "plain/text")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w (%v)", ErrNoCamera, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	dec, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(raw)))
	if err != nil {
		return "", fmt.Errorf("%w: unexpected answer from the camera", ErrNoCamera)
	}
	var v map[string]string
	if err := json.Unmarshal(dec, &v); err != nil || v["sdp"] == "" {
		return "", fmt.Errorf("%w: unexpected answer from the camera", ErrNoCamera)
	}
	return fixCrealitySDP(v["sdp"])
}

// fixCrealitySDP drops the first codec of the video (the camera sends the
// second) and the duplicate x-google fmtp line pion cannot parse.
func fixCrealitySDP(value string) (string, error) {
	var sd sdp.SessionDescription
	if err := sd.UnmarshalString(value); err != nil {
		return "", err
	}
	if len(sd.MediaDescriptions) == 0 || len(sd.MediaDescriptions[0].MediaName.Formats) < 2 {
		return value, nil
	}
	md := sd.MediaDescriptions[0]
	skip := md.MediaName.Formats[0]
	md.MediaName.Formats = md.MediaName.Formats[1:]
	attrs := make([]sdp.Attribute, 0, len(md.Attributes))
	for _, a := range md.Attributes {
		if (a.Key == "fmtp" || a.Key == "rtpmap") && (strings.HasPrefix(a.Value, skip+" ") || strings.Contains(a.Value, "x-google")) {
			continue
		}
		attrs = append(attrs, a)
	}
	md.Attributes = attrs
	b, err := sd.Marshal()
	if err != nil {
		return "", err
	}
	return string(b), nil
}
