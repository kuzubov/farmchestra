package discovery

import "testing"

func TestParseARP(t *testing.T) {
	windows := "Interface: 192.168.1.3 --- 0x5\r\n  Internet Address      Physical Address      Type\r\n" +
		"  192.168.1.10          02-00-5e-10-00-01     dynamic   \r\n  192.168.1.255         ff-ff-ff-ff-ff-ff     static    \r\n"
	linux := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.11     0x1         0x2         02:00:5e:10:00:02     *        eth0\n"
	darwin := "? (192.168.1.2) at 02:00:5e:10:00:03 on en0 ifscope [ethernet]\n? (192.168.1.7) at 0:1:2:3:4:5 on en0\n"

	m := parseARP(windows + linux + darwin)
	want := map[string]string{
		"192.168.1.10": "02:00:5e:10:00:01",
		"192.168.1.11": "02:00:5e:10:00:02",
		"192.168.1.2":  "02:00:5e:10:00:03",
		"192.168.1.7":  "00:01:02:03:04:05",
	}
	for ip, mac := range want {
		if m[ip] != mac {
			t.Errorf("%s = %q, want %q", ip, m[ip], mac)
		}
	}
	if _, ok := m["192.168.1.255"]; ok {
		t.Error("broadcast entry must be skipped")
	}
}
