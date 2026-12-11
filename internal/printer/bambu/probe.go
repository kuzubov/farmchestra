package bambu

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/eclipse/paho.mqtt.golang/packets"
)

var (
	// ErrBadCode: the printer refused the access code.
	ErrBadCode = errors.New("wrong access code")
	// ErrUnreachable: nothing answers on the MQTT port at that address.
	ErrUnreachable = errors.New("printer not reachable (is it on, in LAN mode, with Developer Mode enabled?)")
)

// CheckAccess connects to the printer at host with the access code and waits for
// a status report. It returns the printer's serial number. serial may be empty
// when unknown; the H2 series then reveal it on a wildcard subscription.
func CheckAccess(ctx context.Context, host, code, serial string) (string, error) {
	// Tell "nothing there" from "refused": some firmwares just drop the session on a bad code.
	conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(mqttPort)))
	if err != nil {
		return "", ErrUnreachable
	}
	conn.Close()

	topic := reportTopicAll
	if validSerial(serial) {
		topic = "device/" + serial + "/report"
	}
	got := make(chan string, 1)
	opts := mqtt.NewClientOptions().
		AddBroker(fmt.Sprintf("ssl://%s:%d", host, mqttPort)).
		SetClientID("farmchestra-check-" + randHex(4)).
		SetUsername(mqttUser).
		SetPassword(code).
		SetTLSConfig(&tls.Config{InsecureSkipVerify: true}).
		SetConnectTimeout(6 * time.Second).
		SetConnectRetry(false).
		SetAutoReconnect(false)
	opts.SetOnConnectHandler(func(c mqtt.Client) {
		c.Subscribe(topic, 0, func(_ mqtt.Client, m mqtt.Message) {
			s := serialFromTopic(m.Topic())
			select {
			case got <- s:
			default:
			}
		})
		if validSerial(serial) {
			c.Publish("device/"+serial+"/request", 0, false, `{"pushing":{"sequence_id":"0","command":"pushall","version":1,"push_target":1}}`)
		}
	})
	c := mqtt.NewClient(opts)
	tok := c.Connect()
	if !tok.WaitTimeout(10 * time.Second) {
		c.Disconnect(0)
		return "", ErrUnreachable
	}
	if err := tok.Error(); err != nil {
		if errors.Is(err, packets.ErrorRefusedBadUsernameOrPassword) || errors.Is(err, packets.ErrorRefusedNotAuthorised) {
			return "", ErrBadCode
		}
		return "", fmt.Errorf("%w (%v)", ErrBadCode, err)
	}
	defer c.Disconnect(100)
	select {
	case s := <-got:
		if s == "" {
			s = serial
		}
		return s, nil
	case <-time.After(10 * time.Second):
		return "", errNoReport
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
