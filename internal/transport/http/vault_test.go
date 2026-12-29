package http_test

import (
	"bytes"
	"testing"

	"github.com/gustavoz65/jarvis-agent/internal/security"
	"github.com/gustavoz65/jarvis-agent/internal/testllm"
	"github.com/gustavoz65/jarvis-agent/internal/vault"
)

func TestTheVaultGivesNothingBack(t *testing.T) {
	t.Parallel()
	a, base, _ := withModel(t, map[string]string{"JARVIS_VAULT_KEY": security.NewKey()}, func(testllm.Request) testllm.Reply { return testllm.Say("ok") })
	ana, u := login(t, a, base, "Ana")
	bia, _ := login(t, a, base, "Bia")
	save := map[string]any{"name": "Shop", "url": "shop.test/login", "username": "ana", "password": "correct horse"}
	var l vault.Login
	ana.do("POST", "/v1/logins", save, 200, &l)
	if l.Origin != "https://shop.test" || l.HasCode {
		t.Errorf("saved %+v", l)
	}
	save["password"], save["code_key"] = "battery staple", "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	ana.do("POST", "/v1/logins", save, 200, &l) // the same name replaces it
	var list struct{ Data []map[string]any }
	ana.do("GET", "/v1/logins", nil, 200, &list)
	if len(list.Data) != 1 || list.Data[0]["password"] != nil || list.Data[0]["code_key"] != nil || list.Data[0]["has_code"] != true {
		t.Errorf("listed %+v", list.Data)
	}
	if _, secret, err := a.Vault.Open(t.Context(), u.ID, "Shop"); err != nil || secret.Password != "battery staple" {
		t.Errorf("opened %v", err)
	}
	var stored []byte
	if err := a.Store.Pool().QueryRow(t.Context(), `SELECT secret || convert_to((SELECT string_agg(a::text, '') FROM audit_log a), 'UTF8') FROM logins`).Scan(&stored); err != nil || bytes.Contains(stored, []byte("staple")) || bytes.Contains(stored, []byte("horse")) {
		t.Errorf("the database shows the password (%v)", err)
	}
	bia.do("GET", "/v1/logins", nil, 200, &list)
	if len(list.Data) != 0 {
		t.Error("a user sees the logins of another")
	}
	bia.do("DELETE", "/v1/logins/Shop", nil, 404, nil)
	for _, bad := range []map[string]any{{"name": "x", "url": "http://shop.test", "password": "p"}, {"name": "x", "url": "shop.test"}, {"url": "shop.test", "password": "p"}, {"name": "x", "url": "shop.test", "password": "p", "code_key": "no"}} {
		ana.do("POST", "/v1/logins", bad, 400, nil)
	}
	ana.do("DELETE", "/v1/logins/Shop", nil, 204, nil)
}
