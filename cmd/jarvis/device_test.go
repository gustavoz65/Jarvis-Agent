package main

import "testing"

// The tables are those of the three systems.
func TestPhysicalAddresses(t *testing.T) {
	const linux = "IP address       HW type     Flags       HW address            Mask     Device\n192.168.0.1      0x1         0x2         AA:bb:cc:dd:ee:01     *        eth0\n192.168.0.10     0x1         0x0         00:00:00:00:00:00     *        eth0\n"
	const windows = "\r\nInterface: 192.168.0.5 --- 0x9\r\n  Endereço IP           Endereço físico       Tipo\r\n  192.168.0.1           aa-bb-cc-dd-ee-02     dinâmico\r\n  192.168.0.10          0A-1b-2c-3d-4e-5f     dinâmico\r\n"
	const mac = "? (192.168.0.1) at a:b:cc:dd:ee:3 on en0 ifscope [ethernet]\n? (192.168.0.10) at (incomplete) on en0 ifscope [ethernet]\n"
	for _, c := range []struct{ table, ip, want string }{
		{linux, "192.168.0.1", "aa:bb:cc:dd:ee:01"}, {linux, "192.168.0.10", ""}, {linux, "192.168.0.100", ""},
		{windows, "192.168.0.1", "aa:bb:cc:dd:ee:02"}, {windows, "192.168.0.10", "0a:1b:2c:3d:4e:5f"}, {windows, "192.168.0.5", ""},
		{mac, "192.168.0.1", "0a:0b:cc:dd:ee:03"}, {mac, "192.168.0.10", ""},
	} {
		if got := findMAC(c.table, c.ip); got != c.want {
			t.Errorf("%s: %q, want %q", c.ip, got, c.want)
		}
	}
}
