package api

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/liuziyi16/leopanel/internal/store"
)

// Browser bookmark import (Netscape HTML from Chrome / Edge /
// Firefox): preview the folder tree first, then merge-import folders
// as groups (nested paths flattened "父 / 子", root links into
// 「导入书签」) in compact or card display mode, optionally deduping
// by normalized URL. Session-only, like backup import: a token must
// not be able to flood the panel with thousands of cards.

const (
	maxBookmarkBytes  = 10 << 20
	maxBookmarkLinks  = 10000
	maxBookmarkDepth  = 32
	bookmarkRootName  = "根目录"
	bookmarkRootGroup = "导入书签"
)

type bookmarkLink struct {
	Title string
	URL   string
}

type bookmarkFolder struct {
	Name     string // own name ('' for the root)
	Path     string // flattened "父 / 子" ('' for the root)
	Links    []bookmarkLink
	Children []*bookmarkFolder
}

type bookmarkParseResult struct {
	Root         *bookmarkFolder
	TotalLinks   int // valid http(s) links collected (capped)
	InvalidLinks int
	TotalFolders int // H3 folders (root excluded)
}

var bookmarkTagPattern = regexp.MustCompile(`(?is)<(/?)(dl|dt|h3|a)\b([^>]*)>`)

// parseBookmarks parses Netscape bookmark HTML leniently: H3 = folder,
// DL nesting = hierarchy, A HREF = link. Entities are decoded, only
// http(s) URLs with a host count as valid, malformed markup degrades
// to "links land in the current folder" instead of failing.
func parseBookmarks(data []byte) bookmarkParseResult {
	root := &bookmarkFolder{}
	result := bookmarkParseResult{Root: root}
	// stack holds the folder chain; transparent DLs push the same
	// folder again so </DL> pops stay balanced.
	stack := []*bookmarkFolder{root}
	// pendingFolder: an H3 folder was just pushed and its <DL> has
	// not been seen yet — that DL is transparent, and a following
	// sibling H3 first pops the (empty) pending folder.
	pendingFolder := false
	current := func() *bookmarkFolder { return stack[len(stack)-1] }

	matches := bookmarkTagPattern.FindAllSubmatchIndex(data, -1)
	for i, m := range matches {
		if result.TotalLinks >= maxBookmarkLinks {
			break
		}
		closing := m[3] > m[2] // group 1 == "/"
		tag := strings.ToLower(string(data[m[4]:m[5]]))
		attrs := string(data[m[6]:m[7]])
		// Text between this tag and the next one (H3/A titles).
		text := ""
		if m[1] < len(data) {
			end := len(data)
			if i+1 < len(matches) {
				end = matches[i+1][0]
			}
			text = string(data[m[1]:end])
		}

		switch {
		case tag == "dl" && !closing:
			if pendingFolder {
				pendingFolder = false // the folder's own DL
			} else {
				stack = append(stack, current())
			}
		case tag == "dl" && closing:
			pendingFolder = false
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		case tag == "h3" && !closing:
			if pendingFolder && len(stack) > 1 {
				stack = stack[:len(stack)-1] // previous H3 had no DL
			}
			pendingFolder = false
			if len(stack) > maxBookmarkDepth {
				continue // absurd nesting: links stay in current folder
			}
			name := cleanBookmarkText(text)
			if name == "" {
				name = "未命名文件夹"
			}
			parent := current()
			var folder *bookmarkFolder
			for _, child := range parent.Children {
				if child.Name == name {
					folder = child // merge same-name siblings
					break
				}
			}
			if folder == nil {
				folder = &bookmarkFolder{Name: name}
				if parent.Path == "" {
					folder.Path = name
				} else {
					folder.Path = parent.Path + " / " + name
				}
				parent.Children = append(parent.Children, folder)
				result.TotalFolders++
			}
			stack = append(stack, folder)
			pendingFolder = true
		case tag == "a" && !closing:
			href := bookmarkHref(attrs)
			rawURL := strings.TrimSpace(html.UnescapeString(href))
			u, err := url.Parse(rawURL)
			if rawURL == "" || len(rawURL) > maxCardURLLength || err != nil ||
				(u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				result.InvalidLinks++
				continue
			}
			title := cleanBookmarkText(text)
			if title == "" {
				title = u.Hostname()
			}
			folder := current()
			folder.Links = append(folder.Links,
				bookmarkLink{Title: title, URL: rawURL})
			result.TotalLinks++
		}
	}
	return result
}

// bookmarkHref extracts the HREF attribute value from an <A ...> tag's
// attribute text (quoted or bare, any case).
func bookmarkHref(attrs string) string {
	for _, m := range attrPattern.FindAllStringSubmatch(attrs, -1) {
		if !strings.EqualFold(m[1], "href") {
			continue
		}
		for _, v := range m[2:] {
			if v != "" {
				return v
			}
		}
		return ""
	}
	return ""
}

func cleanBookmarkText(raw string) string {
	text := html.UnescapeString(tagStripPattern.ReplaceAllString(raw, " "))
	text = strings.TrimSpace(spacePattern.ReplaceAllString(text, " "))
	if runes := []rune(text); len(runes) > 200 {
		text = strings.TrimSpace(string(runes[:200]))
	}
	return text
}

// --- preview shapes ---

type bookmarkFolderView struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Count int    `json:"count"` // links directly in this folder
}

type bookmarkTreeNode struct {
	Name     string             `json:"name"`
	Path     string             `json:"path"`
	Count    int                `json:"count"`
	Children []bookmarkTreeNode `json:"children"`
}

func bookmarkTreeOf(folder *bookmarkFolder) bookmarkTreeNode {
	node := bookmarkTreeNode{
		Name: folder.Name, Path: folder.Path,
		Count: len(folder.Links), Children: []bookmarkTreeNode{},
	}
	for _, child := range folder.Children {
		node.Children = append(node.Children, bookmarkTreeOf(child))
	}
	return node
}

// bookmarkPreview builds the preview payload: flat folder list
// (pre-order, root first when it has links) plus the nested tree.
func bookmarkPreview(parsed bookmarkParseResult) map[string]any {
	folders := []bookmarkFolderView{}
	if len(parsed.Root.Links) > 0 {
		folders = append(folders, bookmarkFolderView{
			Path: "", Name: bookmarkRootName, Count: len(parsed.Root.Links)})
	}
	var walk func(f *bookmarkFolder)
	walk = func(f *bookmarkFolder) {
		for _, child := range f.Children {
			folders = append(folders, bookmarkFolderView{
				Path: child.Path, Name: child.Name, Count: len(child.Links)})
			walk(child)
		}
	}
	walk(parsed.Root)

	tree := []bookmarkTreeNode{}
	if len(parsed.Root.Links) > 0 {
		tree = append(tree, bookmarkTreeNode{
			Name: bookmarkRootName, Path: "",
			Count: len(parsed.Root.Links), Children: []bookmarkTreeNode{}})
	}
	for _, child := range parsed.Root.Children {
		tree = append(tree, bookmarkTreeOf(child))
	}
	return map[string]any{
		"totalLinks":   parsed.TotalLinks,
		"totalFolders": parsed.TotalFolders,
		"invalidLinks": parsed.InvalidLinks,
		"folders":      folders,
		"tree":         tree,
	}
}

// readBookmarkUpload reads the multipart 'file' field (10MB cap) and
// parses it. On failure it writes the error response itself.
func readBookmarkUpload(w http.ResponseWriter, r *http.Request) (bookmarkParseResult, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBookmarkBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "书签文件上传无效（需 multipart file 字段，≤10MB）")
		return bookmarkParseResult{}, false
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少书签文件（file 字段）")
		return bookmarkParseResult{}, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBookmarkBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "读取书签文件失败")
		return bookmarkParseResult{}, false
	}
	if len(data) > maxBookmarkBytes {
		writeError(w, http.StatusBadRequest, "书签文件过大（最多 10MB）")
		return bookmarkParseResult{}, false
	}
	return parseBookmarks(data), true
}

// handleBookmarksPreview: POST /api/bookmarks/preview (multipart).
func (s *Server) handleBookmarksPreview(w http.ResponseWriter, r *http.Request) {
	// ParseMultipartForm spills large uploads to temp files; always
	// remove them (readBookmarkUpload cannot: import still reads form
	// values after it returns).
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()
	parsed, ok := readBookmarkUpload(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, bookmarkPreview(parsed))
}

// normalizeBookmarkURL is the dedupe key: scheme/host lower-cased,
// default port and fragment dropped, empty path becomes "/".
func normalizeBookmarkURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(raw)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	normalized := scheme + "://" + host + path
	if u.RawQuery != "" {
		normalized += "?" + u.RawQuery
	}
	return normalized
}

// handleBookmarksImport: POST /api/bookmarks/import (multipart file +
// mode=compact|card + dedupe=true|false). Merge-only: folders become
// groups (reusing a same-name group with the same displayMode),
// links become cards appended in file order.
func (s *Server) handleBookmarksImport(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()
	parsed, ok := readBookmarkUpload(w, r)
	if !ok {
		return
	}
	mode := strings.TrimSpace(r.FormValue("mode"))
	if mode == "" {
		mode = "compact"
	}
	if mode != "compact" && mode != "card" {
		writeError(w, http.StatusBadRequest, "mode 必须是 compact / card")
		return
	}
	dedupe := true
	if raw := strings.TrimSpace(r.FormValue("dedupe")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "dedupe 必须是 true / false")
			return
		}
		dedupe = v
	}

	groups, err := s.st.ListGroups()
	if err != nil {
		storeError(w, err)
		return
	}
	existingGroup := map[string]store.Group{}
	for _, g := range groups {
		key := g.Name + "\x00" + store.NormalizeDisplayMode(g.DisplayMode)
		if _, exists := existingGroup[key]; !exists {
			existingGroup[key] = g
		}
	}
	seenURL := map[string]bool{}
	if dedupe {
		cards, err := s.st.ListCards()
		if err != nil {
			storeError(w, err)
			return
		}
		for _, c := range cards {
			for _, raw := range append([]string{c.LanURL}, c.OtherURLs...) {
				if strings.TrimSpace(raw) != "" {
					seenURL[normalizeBookmarkURL(raw)] = true
				}
			}
		}
	}

	skippedDuplicates := 0
	var batch []store.GroupCards
	batchIndex := map[string]int{} // group name -> batch entry (merge same-name)
	// Pre-order: root first, then folders depth-first, matching the
	// preview's flat list order.
	var collect func(folder *bookmarkFolder, groupName string)
	collect = func(folder *bookmarkFolder, groupName string) {
		var cards []store.Card
		for _, link := range folder.Links {
			if dedupe {
				key := normalizeBookmarkURL(link.URL)
				if seenURL[key] {
					skippedDuplicates++
					continue
				}
				seenURL[key] = true
			}
			cards = append(cards, store.Card{
				Name: link.Title, LanURL: link.URL,
				Icon: "", IconStyle: "online", Size: "1x2", Note: "",
			})
		}
		if len(cards) > 0 {
			if idx, ok := batchIndex[groupName]; ok {
				batch[idx].Cards = append(batch[idx].Cards, cards...)
			} else {
				group := store.Group{Name: groupName, DisplayMode: mode}
				if existing, ok := existingGroup[groupName+"\x00"+mode]; ok {
					group = existing
				}
				batchIndex[groupName] = len(batch)
				batch = append(batch, store.GroupCards{Group: group, Cards: cards})
			}
		}
		for _, child := range folder.Children {
			collect(child, child.Path)
		}
	}
	collect(parsed.Root, bookmarkRootGroup)

	groupsCreated, cardsCreated, err := s.st.CreateGroupsAndCards(batch)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"groupsCreated":     groupsCreated,
		"cardsCreated":      cardsCreated,
		"skippedDuplicates": skippedDuplicates,
		"skippedInvalid":    parsed.InvalidLinks,
		"totalLinks":        parsed.TotalLinks,
	})
}
