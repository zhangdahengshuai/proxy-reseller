package upstream

import "testing"

func TestParse(t *testing.T) {
	raw := "1.2.3.4:443:u:p:with:colon\r\n1.2.3.4:443:dupe:x\nbad response\n2001:db8::1:443:u:p\n5.6.7.8:0:u:p\n"
	got := Parse(raw)
	if len(got) != 1 {
		t.Fatalf("got %d proxies", len(got))
	}
	if got[0].Pass != "p:with:colon" {
		t.Fatalf("password was split: %q", got[0].Pass)
	}
}
