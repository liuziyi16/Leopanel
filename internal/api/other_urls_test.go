package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

func TestOtherURLsValidation(t *testing.T) {
	others := []string{"https://a.example.com", "http://100.68.2.33:8080", "https://b.example.com"}
	card, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", OtherURLs: others})
	if err != nil || len(card.OtherURLs) != 3 {
		t.Fatalf("validate = %+v err=%v", card, err)
	}
	tooMany := make([]string, store.MaxOtherURLs+1)
	for i := range tooMany {
		tooMany[i] = "https://a.example.com"
	}
	if _, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", OtherURLs: tooMany}); err == nil {
		t.Error("too many otherUrls accepted")
	}
	if _, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", OtherURLs: []string{"javascript:alert(1)"}}); err == nil {
		t.Error("bad otherUrl accepted")
	}
	req := &serviceRequest{Type: "qb", Name: "qB", URL: "http://192.168.1.10:8080", OpenOtherURLs: others}
	if _, _, err := validateServiceInput(req); err != nil || len(req.OpenOtherURLs) != 3 {
		t.Fatalf("service validate = %+v err=%v", req.OpenOtherURLs, err)
	}
	bad := &serviceRequest{Type: "qb", Name: "qB", URL: "http://192.168.1.10:8080", OpenOtherURLs: []string{"ftp://x.example.com"}}
	if _, _, err := validateServiceInput(bad); err == nil {
		t.Error("bad openOtherUrl accepted")
	}
}

func TestMCPUpdateCardOtherURLs(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "")
	groups, _ := st.ListGroups()
	created, err := st.CreateCard(store.Card{
		GroupID: groups[0].ID, Name: "多地址",
		OtherURLs: []string{"https://a.example.com", "http://100.68.2.33:8080", "https://b.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var update *mcpTool
	for i, tool := range srv.mcpTools() {
		if tool.Name == "update_card" {
			update = &srv.mcpTools()[i]
		}
	}
	if update == nil {
		t.Fatal("update_card missing")
	}
	// 旧字段部分更新只动槽位，第三个保留
	args, _ := json.Marshal(map[string]any{"id": created.ID, "wanUrl": "https://c.example.com"})
	out, err := update.Run(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	card := out.(store.Card)
	if len(card.OtherURLs) != 3 || card.OtherURLs[0] != "https://c.example.com" || card.OtherURLs[2] != "https://b.example.com" {
		t.Errorf("legacy slot update = %+v", card.OtherURLs)
	}
	// 完整列表替换
	args, _ = json.Marshal(map[string]any{"id": created.ID, "otherUrls": []string{"https://only.example.com"}})
	out, err = update.Run(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if card = out.(store.Card); len(card.OtherURLs) != 1 || card.WanURL != "https://only.example.com" || card.CustomURL != "" {
		t.Errorf("list replace = %+v", card)
	}
}

func TestBackupOtherURLsRoundTrip(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "")
	groups, _ := st.ListGroups()
	others := []string{"https://a.example.com", "http://100.68.2.33:8080", "https://b.example.com"}
	if _, err := st.CreateCard(store.Card{GroupID: groups[0].ID, Name: "多地址", OtherURLs: others}); err != nil {
		t.Fatal(err)
	}
	backup, err := srv.buildBackup()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(backup)
	if !strings.Contains(string(raw), `"otherUrls":["https://a.example.com","http://100.68.2.33:8080","https://b.example.com"]`) {
		t.Fatalf("export missing otherUrls: %s", raw)
	}
	// 旧备份（无 otherUrls，只有 wan/custom）导入不丢
	var file backupFile
	if err := json.Unmarshal([]byte(`{"app":"leopanel","version":1,"groups":[{"id":9,"name":"旧组"}],"cards":[{"id":1,"groupId":9,"name":"旧卡","wanUrl":"https://a.example.com","customUrl":"http://100.68.2.33:8080"}],"widgets":[],"importantDates":[],"settings":{}}`), &file); err != nil {
		t.Fatal(err)
	}
	data, _, err := srv.validateBackup(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Cards) != 1 || len(data.Cards[0].OtherURLs) != 2 {
		t.Errorf("old backup cards = %+v", data.Cards)
	}
}
