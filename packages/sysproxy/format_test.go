package sysproxy

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const standardBypass = "localhost,127.0.0.0/8,::1,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,169.254.0.0/16,fc00::/7,fe80::/10,*.local,control.example,2001:db8::7"
const windowsBypass = "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;169.254.*;[::1];*.local;<local>;control.example;[2001:db8::7]"

var testHosts = []string{"control.example", "2001:db8::7"}

func TestPlatformFormats(t *testing.T) {
	hosts := append([]string{}, testHosts...)
	hosts = append(hosts, "", "[2001:db8::1]", "fe80::1%eth0", "bad:80", "https://host", "x,y", "*.bad", "..", "x\ny", "-host", "host-", "x;y")
	for _, test := range []struct{ backend, key, bypass string }{
		{"gnome", "ignore-hosts", "['" + strings.ReplaceAll(standardBypass, ",", "', '") + "']"},
		{"kde", "NoProxyFor", standardBypass}, {"networksetup", "bypass", strings.ReplaceAll(standardBypass, ",", "\n")},
		{"wininet", "bypass", windowsBypass},
	} {
		settings := desired(test.backend, 17890, hosts)
		if settings[test.key] != value(test.bypass) {
			t.Errorf("%s bypass format", test.backend)
		}
		if test.backend == "networksetup" {
			for _, proto := range []string{"http", "https", "socks"} {
				if settings[proto+".host"] != value("127.0.0.1") || settings[proto+".port"] != value("17890") || settings[proto+".enabled"] != value("on") {
					t.Errorf("macOS %s endpoint format", proto)
				}
			}
		}
		if test.backend == "wininet" && settings["server"] != value("http=127.0.0.1:17890;https=127.0.0.1:17890;socks=127.0.0.1:17890") {
			t.Error("incorrect WinINet server format")
		}
	}
}
func TestRecordJSON(t *testing.T) {
	for _, backend := range []string{"gnome", "kde", "wininet", "networksetup"} {
		original := Settings{"unset": {}, "empty": value(""), "default": {false, "inherited"}}
		r := Record{backend, "target", original, desired(backend, 21807, testHosts)}
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var got Record
		if err = json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(r, got) {
			t.Fatal("record did not round trip")
		}
	}
}
