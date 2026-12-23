package store

import (
	"reflect"
	"testing"
)

func TestOtherURLsMigrationAndSync(t *testing.T) {
	// 0/1/2 个旧其他地址迁移
	if got := ParseOtherURLs("[]"); len(got) != 0 {
		t.Errorf("empty = %v", got)
	}
	if got := ParseOtherURLs("", "https://a.example.com"); !reflect.DeepEqual(got, []string{"https://a.example.com"}) {
		t.Errorf("one legacy = %v", got)
	}
	if got := ParseOtherURLs("[]", "https://a.example.com", "http://100.68.2.33:8080"); len(got) != 2 {
		t.Errorf("two legacy = %v", got)
	}
	// N 个列表权威，wan/custom 同步前两个（回滚兼容）
	c := Card{OtherURLs: []string{"https://a.example.com", "http://100.68.2.33:8080", "https://b.example.com"}}
	c.NormalizeAddresses()
	if c.WanURL != "https://a.example.com" || c.CustomURL != "http://100.68.2.33:8080" || len(c.OtherURLs) != 3 {
		t.Errorf("sync = %+v", c)
	}
	// 清理空行/重复/上限
	many := make([]string, 12)
	for i := range many {
		many[i] = "https://x.example.com/" + string(rune('a'+i))
	}
	if got := CleanOtherURLs(append([]string{"", " https://a.example.com ", "https://a.example.com"}, many...)); len(got) != MaxOtherURLs {
		t.Errorf("cap = %d %v", len(got), got)
	}
}

func TestCardOtherURLsRoundTrip(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	groups, _ := st.ListGroups()
	others := []string{"https://a.example.com", "http://100.68.2.33:8080", "https://b.example.com"}
	created, err := st.CreateCard(Card{GroupID: groups[0].ID, Name: "多地址", LanURL: "http://192.168.1.10:8080", OtherURLs: others})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(created.OtherURLs, others) || created.WanURL != others[0] || created.CustomURL != others[1] {
		t.Errorf("created = %+v", created)
	}
	// 旧字段建卡自动并入列表
	legacy, err := st.CreateCard(Card{GroupID: groups[0].ID, Name: "旧卡", WanURL: others[0], CustomURL: others[1]})
	if err != nil || len(legacy.OtherURLs) != 2 {
		t.Errorf("legacy = %+v err=%v", legacy, err)
	}
	// 复制保留全部
	dup, err := st.DuplicateCard(created.ID)
	if err != nil || !reflect.DeepEqual(dup.OtherURLs, others) {
		t.Errorf("dup = %+v err=%v", dup, err)
	}
	// 清空全部
	created.OtherURLs = []string{}
	created.WanURL, created.CustomURL = "", ""
	updated, err := st.UpdateCard(created)
	if err != nil || len(updated.OtherURLs) != 0 || updated.WanURL != "" {
		t.Errorf("cleared = %+v err=%v", updated, err)
	}
}
