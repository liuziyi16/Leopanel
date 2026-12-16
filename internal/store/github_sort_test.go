package store

import "testing"

func TestGithubRepoSortAndReorder(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// 清掉种子仓库，只测本用例
	repos, _ := st.ListGithubRepos()
	for _, r := range repos {
		st.DeleteGithubRepo(r.ID)
	}
	a, _ := st.CreateGithubRepo("zeta/one")
	b, _ := st.CreateGithubRepo("alpha/two")
	c, _ := st.CreateGithubRepo("mid/three")
	repos, err = st.ListGithubRepos()
	if err != nil || len(repos) != 3 {
		t.Fatalf("list: %v %d", err, len(repos))
	}
	// 新建按加入顺序（sort 递增），不是字母序
	if repos[0].ID != a.ID || repos[1].ID != b.ID || repos[2].ID != c.ID {
		t.Fatalf("create order = %v", []int64{repos[0].ID, repos[1].ID, repos[2].ID})
	}
	if err := st.ReorderGithubRepos([]int64{c.ID, a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	repos, _ = st.ListGithubRepos()
	if repos[0].ID != c.ID || repos[1].ID != a.ID || repos[2].ID != b.ID {
		t.Fatalf("reordered = %v", []int64{repos[0].ID, repos[1].ID, repos[2].ID})
	}
	if repos[0].Sort != 0 || repos[2].Sort != 2 {
		t.Fatalf("sort values %d %d", repos[0].Sort, repos[2].Sort)
	}
	// 排序后再新建排到最后
	d, _ := st.CreateGithubRepo("new/four")
	repos, _ = st.ListGithubRepos()
	if repos[len(repos)-1].ID != d.ID {
		t.Fatal("new repo should be last")
	}
}
