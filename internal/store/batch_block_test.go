package store

import "testing"

func TestBatchBlockUnblockAndBind(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	n, err := st.BlockContainers([]string{"a", "b", "a"})
	if err != nil || n != 2 {
		t.Fatalf("block n=%d err=%v", n, err)
	}
	n, err = st.BlockContainers([]string{"a", "c"})
	if err != nil || n != 1 {
		t.Fatalf("reblock n=%d err=%v", n, err)
	}
	n, err = st.UnblockContainers([]string{"a", "missing"})
	if err != nil || n != 1 {
		t.Fatalf("unblock n=%d err=%v", n, err)
	}
	blocked, _ := st.ListBlockedContainers()
	if len(blocked) != 2 {
		t.Fatalf("blocked=%+v", blocked)
	}

	g, err := st.CreateGroup("DockerAPP", "", "", false, "card")
	if err != nil {
		t.Fatal(err)
	}
	c1, err := st.CreateCard(Card{GroupID: g.ID, Name: "02qbittorrent"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := st.CreateCard(Card{GroupID: g.ID, Name: "x", ContainerName: "keep"})
	if err != nil {
		t.Fatal(err)
	}
	bound, err := st.BindCardsToContainers(map[int64]string{
		c1.ID: "02qbittorrent", c2.ID: "steal"})
	if err != nil || len(bound) != 1 || bound[0].ContainerName != "02qbittorrent" {
		t.Fatalf("bound=%+v err=%v", bound, err)
	}
	again, _ := st.GetCard(c2.ID)
	if again.ContainerName != "keep" {
		t.Fatalf("existing binding overwritten: %+v", again)
	}
}
