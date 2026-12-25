package api

import (
	"testing"

	"github.com/liuziyi16/leopanel/internal/store"
)

func TestIpLabelCardValidationAndExistence(t *testing.T) {
	if _, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", LabelPort: 70000}); err == nil {
		t.Error("labelPort out of range accepted")
	}
	if _, err := validateCardInput(cardRequest{GroupID: 1, Name: "x", LabelScheme: "ftp"}); err == nil {
		t.Error("bad labelScheme accepted")
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := New(st, nil, "")
	if err := srv.checkCardIpLabels(store.Card{IpLabelIds: []int64{999}}); err == nil {
		t.Error("nonexistent label reference accepted")
	}
	label, err := st.CreateIpLabel(store.IpLabel{Name: "LAN", Host: "192.168.110.33"})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.checkCardIpLabels(store.Card{IpLabelIds: []int64{label.ID}}); err != nil {
		t.Errorf("existing label rejected: %v", err)
	}
	// MCP label tools present and count sane.
	names := map[string]bool{}
	for _, tool := range srv.mcpTools() {
		names[tool.Name] = true
	}
	for _, want := range []string{"list_ip_labels", "create_ip_label", "update_ip_label", "delete_ip_label", "reorder_ip_labels"} {
		if !names[want] {
			t.Errorf("MCP tool %s missing", want)
		}
	}
}
