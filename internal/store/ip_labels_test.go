package store

import "testing"

func TestIpLabelsCardGeneratedURLsFollowEdits(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	g, err := st.CreateGroup("Docker", "", "", false, "card")
	if err != nil {
		t.Fatal(err)
	}
	lan, err := st.CreateIpLabel(IpLabel{Name: "LAN", Host: "192.168.110.33"})
	if err != nil {
		t.Fatal(err)
	}
	ts, err := st.CreateIpLabel(IpLabel{Name: "Tailscale", Host: "100.68.2.33"})
	if err != nil {
		t.Fatal(err)
	}
	card, err := st.CreateCard(Card{
		GroupID: g.ID, Name: "qB", ContainerName: "qb",
		IpLabelIds: []int64{lan.ID, ts.ID}, LabelPort: 8080,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(card.LabelUrls) != 2 || card.LabelUrls[0] != "http://192.168.110.33:8080" ||
		card.LabelUrls[1] != "http://100.68.2.33:8080" {
		t.Fatalf("generated urls: %v", card.LabelUrls)
	}
	// Label IP edit propagates to referencing cards (single source).
	if _, err := st.UpdateIpLabel(IpLabel{ID: lan.ID, Name: "LAN", Host: "192.168.110.99"}); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetCard(card.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LabelUrls[0] != "http://192.168.110.99:8080" {
		t.Fatalf("label edit did not follow: %v", got.LabelUrls)
	}
	// Delete strips references.
	if err := st.DeleteIpLabel(ts.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = st.GetCard(card.ID)
	if len(got.IpLabelIds) != 1 || len(got.LabelUrls) != 1 {
		t.Fatalf("after delete: ids=%v urls=%v", got.IpLabelIds, got.LabelUrls)
	}
	// Reorder + validation.
	if _, err := st.CreateIpLabel(IpLabel{Name: "bad", Host: "999.1.1.1"}); err == nil {
		t.Fatal("invalid IPv4 accepted")
	}
	if _, err := st.CreateIpLabel(IpLabel{Name: "bad", Host: "http://x:8080/p"}); err == nil {
		t.Fatal("scheme/port host accepted")
	}
	dom, err := st.CreateIpLabel(IpLabel{Name: "域名", Host: "nas.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReorderIpLabels([]int64{dom.ID, lan.ID}); err != nil {
		t.Fatal(err)
	}
	labels, _ := st.ListIpLabels()
	if labels[0].ID != dom.ID {
		t.Fatalf("reorder: %+v", labels)
	}
	// Old hand-written card untouched.
	old, err := st.CreateCard(Card{GroupID: g.ID, Name: "旧", LanURL: "http://192.168.1.5:5000"})
	if err != nil {
		t.Fatal(err)
	}
	if len(old.LabelUrls) != 0 || old.AllURLs()[0] != "http://192.168.1.5:5000" {
		t.Fatalf("old card: %+v", old)
	}
}

func TestIpLabelsBackupRoundTripRemapsIds(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	g, _ := st.CreateGroup("Docker", "", "", false, "card")
	lan, _ := st.CreateIpLabel(IpLabel{Name: "LAN", Host: "192.168.110.33"})
	if _, err := st.CreateCard(Card{GroupID: g.ID, Name: "qB",
		IpLabelIds: []int64{lan.ID}, LabelPort: 8080}); err != nil {
		t.Fatal(err)
	}
	groups, cards, _, _, err := st.BackupSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	labels, _ := st.ListIpLabels()

	st2, err := Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	res, err := st2.ApplyBackup(BackupData{
		Groups: groups, Cards: cards, IpLabels: labels,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.IpLabels != 1 || res.Cards != 1 {
		t.Fatalf("result: %+v", res)
	}
	imported, _ := st2.ListCards()
	if len(imported) != 1 || len(imported[0].LabelUrls) != 1 ||
		imported[0].LabelUrls[0] != "http://192.168.110.33:8080" {
		t.Fatalf("imported card: %+v", imported)
	}
	// Merge re-import reuses label, skips duplicate card.
	res, err = st2.ApplyBackup(BackupData{
		Groups: groups, Cards: cards, IpLabels: labels,
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.IpLabels != 0 {
		t.Fatalf("merge should reuse label: %+v", res)
	}
	// Old backup (no labels field): references dropped, no error.
	st3, err := Open(t.TempDir())
	if err != nil { t.Fatal(err) }
	if _, err := st3.ApplyBackup(BackupData{Groups: groups, Cards: cards}, false); err != nil {
		t.Fatal(err)
	}
	c3, _ := st3.ListCards()
	if len(c3) != 1 || len(c3[0].IpLabelIds) != 0 {
		t.Fatalf("old backup card: %+v", c3)
	}
}
