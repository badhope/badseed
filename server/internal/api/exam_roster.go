package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"badseed.local/internal/store"
)

// ---------- 学科模板 ----------

type examTemplateDef struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Subject      string `json:"subject"`
	Desc         string `json:"desc"`
	Instructions string `json:"instructions"`
}

var examTemplateDefs = []examTemplateDef{
	{ID: "general", Name: "通用模板", Desc: "适合大多数笔试科目与常规题型。", Instructions: ""},
	{
		ID: "math_steps", Name: "数学步骤分", Subject: "数学",
		Desc:         "按列式、推导、结果、答句给步骤分，同一错误不重复扣。",
		Instructions: "按数学步骤评分：列式/公式、推导过程、计算结果、单位与答句分别给分；思路正确但算错给步骤分；同一处错误后续不重复扣分；评分细则建议每行写一个采分点（分值 要点）。",
	},
	{
		ID: "physics_calc", Name: "物理计算", Subject: "物理",
		Desc:         "公式、代入、结果、单位分开给分，强调单位和有效数字。",
		Instructions: "按物理规范评分：必要公式、代入数据、计算结果、单位与有效数字分项给分；漏单位或单位错误按细则扣分；实验题注意控制变量与结论表述。",
	},
	{
		ID: "chem", Name: "化学方程式", Subject: "化学",
		Desc:         "化学方程式注意配平、条件、沉淀气体符号与单位。",
		Instructions: "按化学评分规范：化学方程式检查配平、反应条件、气体/沉淀符号；计算题检查关系式、代入、结果与单位；文字表述意思对即可。",
	},
	{
		ID: "chinese_essay", Name: "语文作文", Subject: "语文",
		Desc:         "内容、结构、语言、书写分维度评价，给出分档与具体改进。",
		Instructions: "语文作文按内容、结构、语言、书写四个维度评价，先定档再给分，避免只给一个笼统分数；评语要引用学生原文中的具体句子，指出亮点与修改建议。",
	},
	{
		ID: "english_essay", Name: "英语作文", Subject: "英语",
		Desc:         "内容要点、语法词汇、连贯衔接、书写分项给分。",
		Instructions: "英语作文按内容要点覆盖、语法与词汇、连贯衔接、书写规范分项给分；区分拼写错误与表达不地道，给出可操作的修改句；不要因个别小错整体降档。",
	},
	{
		ID: "objective_focus", Name: "客观题+填空", Subject: "",
		Desc:         "选择题、判断题、填空题由规则精确比对，主观题按细则给分。",
		Instructions: "客观题按标准答案精确判分，多空填空按空给分；主观题按采分点给分并在 reason 中写清依据。",
	},
}

func examTemplateDefByID(id string) examTemplateDef {
	id = strings.TrimSpace(strings.ToLower(id))
	for _, t := range examTemplateDefs {
		if t.ID == id {
			return t
		}
	}
	return examTemplateDefs[0]
}

// ---------- 花名册解析 ----------

var (
	reRosterHeaderNo   = regexp.MustCompile(`(?i)学号|考号|座号|编号|students?_?no|student_?id|^id$|^no$`)
	reRosterHeaderName = regexp.MustCompile(`(?i)姓名|名字|学生|name`)
)

func normalizePersonName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		if r == ' ' || r == '\u3000' || r == '\t' || r == '·' || r == '•' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func normalizeStudentNo(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "0")
	return strings.ToLower(s)
}

func parseRosterRows(rows [][]string) ([]store.ExamRosterStudent, error) {
	if len(rows) == 0 {
		return nil, errors.New("名单是空的")
	}
	noCol, nameCol := -1, -1
	start := 0
	first := rows[0]
	for i, c := range first {
		c = strings.TrimSpace(strings.TrimPrefix(c, "\ufeff"))
		if reRosterHeaderNo.MatchString(c) && noCol < 0 {
			noCol = i
		}
		if reRosterHeaderName.MatchString(c) && nameCol < 0 {
			nameCol = i
		}
	}
	if noCol >= 0 || nameCol >= 0 {
		start = 1
	} else if len(first) >= 2 {
		noCol, nameCol = 0, 1
	} else {
		nameCol = 0
	}
	out := []store.ExamRosterStudent{}
	seen := map[string]bool{}
	for i := start; i < len(rows); i++ {
		row := rows[i]
		get := func(idx int) string {
			if idx >= 0 && idx < len(row) {
				return strings.TrimSpace(strings.TrimPrefix(row[idx], "\ufeff"))
			}
			return ""
		}
		no, name := get(noCol), get(nameCol)
		if no == "" && name == "" {
			continue
		}
		if name == "" && noCol < 0 {
			name = no
			no = ""
		}
		if name == "" {
			continue
		}
		key := normalizeStudentNo(no) + "|" + normalizePersonName(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, store.ExamRosterStudent{StudentNo: no, Name: name})
	}
	if len(out) == 0 {
		return nil, errors.New("没有从名单里识别到学生姓名")
	}
	if len(out) > 500 {
		return nil, errors.New("名单人数超过 500，请分批导入")
	}
	return out, nil
}

func parseRosterCSV(data []byte) ([]store.ExamRosterStudent, error) {
	s := strings.TrimSpace(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))))
	if s == "" {
		return nil, errors.New("名单是空的")
	}
	// 统一换行；优先按逗号/制表符解析，失败按空白拆。
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	delim := ','
	for _, ln := range lines {
		if strings.Contains(ln, "\t") {
			delim = '\t'
			break
		}
	}
	rows := make([][]string, 0, len(lines))
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" {
			continue
		}
		if delim == '\t' {
			rows = append(rows, strings.Split(ln, "\t"))
			continue
		}
		r := csv.NewReader(strings.NewReader(ln))
		r.FieldsPerRecord = -1
		rec, err := r.Read()
		if err != nil {
			fields := regexp.MustCompile(`\s+`).Split(ln, -1)
			rows = append(rows, fields)
			continue
		}
		rows = append(rows, rec)
	}
	return parseRosterRows(rows)
}

func xlsxColIndex(ref string) int {
	idx := 0
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			idx = idx*26 + int(r-'A'+1)
		} else if r >= 'a' && r <= 'z' {
			idx = idx*26 + int(r-'a'+1)
		} else {
			break
		}
	}
	return idx - 1
}

func parseRosterXLSX(data []byte) ([]store.ExamRosterStudent, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("无法读取 Excel 文件")
	}
	readZip := func(name string) ([]byte, bool) {
		for _, f := range zr.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					return nil, false
				}
				defer rc.Close()
				b, _ := io.ReadAll(io.LimitReader(rc, 8<<20))
				return b, true
			}
		}
		return nil, false
	}
	var shared []string
	if raw, ok := readZip("xl/sharedStrings.xml"); ok {
		dec := xml.NewDecoder(bytes.NewReader(raw))
		inSI, inT := false, false
		var cur strings.Builder
		for {
			tok, err := dec.Token()
			if err != nil {
				break
			}
			switch t := tok.(type) {
			case xml.StartElement:
				if t.Name.Local == "si" {
					inSI = true
					cur.Reset()
				} else if t.Name.Local == "t" && inSI {
					inT = true
				}
			case xml.EndElement:
				if t.Name.Local == "t" {
					inT = false
				} else if t.Name.Local == "si" {
					shared = append(shared, cur.String())
					inSI = false
				}
			case xml.CharData:
				if inT {
					cur.Write([]byte(t))
				}
			}
		}
	}
	sheetName := ""
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "xl/worksheets/sheet") && strings.HasSuffix(f.Name, ".xml") {
			if sheetName == "" || f.Name < sheetName {
				sheetName = f.Name
			}
		}
	}
	raw, ok := readZip(sheetName)
	if !ok && sheetName != "" {
		return nil, errors.New("上传的 Excel 里没有工作表")
	}
	if !ok {
		return nil, errors.New("上传的 Excel 里没有工作表")
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var rows [][]string
	var row []string
	var cellText strings.Builder
	cellCol := -1
	cellType := ""
	inV, inT, inCell := false, false, false
	flushCell := func() {
		if cellCol < 0 {
			return
		}
		val := cellText.String()
		if cellType == "s" {
			if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= 0 && n < len(shared) {
				val = shared[n]
			}
		}
		for len(row) <= cellCol {
			row = append(row, "")
		}
		row[cellCol] = strings.TrimSpace(val)
		cellCol = -1
		cellType = ""
		cellText.Reset()
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("上传的 Excel 文件内容损坏")
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				row = []string{}
			case "c":
				inCell = true
				cellCol = -1
				cellType = ""
				cellText.Reset()
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						cellCol = xlsxColIndex(a.Value)
					} else if a.Name.Local == "t" {
						cellType = a.Value
					}
				}
			case "v":
				if inCell {
					inV = true
				}
			case "t":
				if inCell {
					inT = true
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "t":
				inT = false
			case "c":
				inCell = false
				flushCell()
			case "row":
				if len(row) > 0 {
					rows = append(rows, row)
				}
				row = nil
			}
		case xml.CharData:
			if inCell && (inV || inT) {
				cellText.Write([]byte(t))
			}
		}
	}
	return parseRosterRows(rows)
}

func parseRosterFile(name string, data []byte) ([]store.ExamRosterStudent, error) {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".xlsx":
		return parseRosterXLSX(data)
	case ".csv", ".txt", ".tsv", ".md", "":
		return parseRosterCSV(data)
	default:
		return parseRosterCSV(data)
	}
}

// ---------- 花名册核对 ----------

type examRosterEntryView struct {
	StudentNo string   `json:"student_no"`
	Name      string   `json:"name"`
	Status    string   `json:"status"` // matched | missing | duplicate | name_mismatch
	PaperIDs  []string `json:"paper_ids"`
	Papers    []string `json:"papers,omitempty"`
}

type examRosterExtra struct {
	PaperID   string `json:"paper_id"`
	StudentNo string `json:"student_no"`
	Name      string `json:"name"`
}

type examRosterCheck struct {
	RosterCount int                   `json:"roster_count"`
	PaperCount  int                   `json:"paper_count"`
	Matched     int                   `json:"matched"`
	Missing     int                   `json:"missing"`
	Duplicate   int                   `json:"duplicate"`
	Unassigned  int                   `json:"unassigned"`
	Entries     []examRosterEntryView `json:"entries"`
	Extras      []examRosterExtra     `json:"extras"`
	Duplicates  []string              `json:"duplicates"`
}

func buildRosterCheck(b store.ExamBatch, papers []store.ExamPaper) examRosterCheck {
	out := examRosterCheck{RosterCount: len(b.Roster), PaperCount: len(papers), Entries: []examRosterEntryView{}, Extras: []examRosterExtra{}, Duplicates: []string{}}
	if len(b.Roster) == 0 {
		// 没有花名册时也检查卷子之间是否重复。
		seen := map[string]int{}
		for _, p := range papers {
			k := normalizeStudentNo(p.StudentNo) + "|" + normalizePersonName(p.StudentName)
			if strings.Trim(k, "|") == "" {
				out.Unassigned++
				continue
			}
			seen[k]++
		}
		for k, n := range seen {
			if n > 1 {
				parts := strings.SplitN(k, "|", 2)
				out.Duplicates = append(out.Duplicates, strings.TrimSpace(parts[1]+" "+parts[0])+" 有 "+strconv.Itoa(n)+" 份")
			}
		}
		return out
	}
	byNo := map[string]int{}
	byName := map[string][]int{}
	for i, r := range b.Roster {
		if strings.TrimSpace(r.StudentNo) != "" {
			byNo[normalizeStudentNo(r.StudentNo)] = i
		}
		if normalizePersonName(r.Name) != "" {
			byName[normalizePersonName(r.Name)] = append(byName[normalizePersonName(r.Name)], i)
		}
		out.Entries = append(out.Entries, examRosterEntryView{StudentNo: r.StudentNo, Name: r.Name, PaperIDs: []string{}})
	}
	for _, p := range papers {
		var idx = -1
		noKey := normalizeStudentNo(p.StudentNo)
		nameKey := normalizePersonName(p.StudentName)
		if noKey != "" {
			if i, ok := byNo[noKey]; ok {
				idx = i
			}
		}
		// 只有试卷缺学号时才允许按姓名兜底匹配；同名多条时优先无学号条目，
		// 仍无法区分就留作「不在名单」，避免把两份同名学生错配到同一人。
		if idx < 0 && noKey == "" && nameKey != "" {
			candidates := byName[nameKey]
			for _, i := range candidates {
				if strings.TrimSpace(b.Roster[i].StudentNo) == "" {
					idx = i
					break
				}
			}
			if idx < 0 && len(candidates) == 1 {
				idx = candidates[0]
			}
		}
		if idx >= 0 {
			e := &out.Entries[idx]
			e.PaperIDs = append(e.PaperIDs, p.ID)
			e.Papers = append(e.Papers, p.FileName)
			if p.StudentName != "" && normalizePersonName(p.StudentName) != normalizePersonName(e.Name) {
				if e.Status != "duplicate" {
					e.Status = "name_mismatch"
				}
			}
			continue
		}
		if p.StudentName == "" && p.StudentNo == "" {
			out.Unassigned++
			continue
		}
		out.Extras = append(out.Extras, examRosterExtra{PaperID: p.ID, StudentNo: p.StudentNo, Name: p.StudentName})
	}
	for i := range out.Entries {
		e := &out.Entries[i]
		switch len(e.PaperIDs) {
		case 0:
			e.Status = "missing"
			out.Missing++
		case 1:
			if e.Status == "" {
				e.Status = "matched"
			}
			out.Matched++
		default:
			e.Status = "duplicate"
			out.Duplicate++
			out.Duplicates = append(out.Duplicates, fmt.Sprintf("%s %s 匹配到 %d 份试卷", e.StudentNo, e.Name, len(e.PaperIDs)))
		}
	}
	// 没有花名册学号时，同名重复也提醒。
	seenNames := map[string]int{}
	for _, p := range papers {
		if p.StudentName != "" {
			seenNames[normalizePersonName(p.StudentName)]++
		}
	}
	for n, c := range seenNames {
		if c > 1 && len(b.Roster) == 0 {
			out.Duplicates = append(out.Duplicates, n+" 有 "+strconv.Itoa(c)+" 份")
		}
	}
	return out
}

// ---------- PDF 拆页 ----------

var errPDFRenderUnavailable = errors.New("服务器没有安装 PDF 页面渲染工具")

const examMaxPDFPages = 80

func (a *API) splitPDFPages(data []byte, baseName string) ([][]byte, []string, error) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return nil, nil, errPDFRenderUnavailable
	}
	dir, err := os.MkdirTemp("", "bs-pdf-*")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(inPath, data, 0o600); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	prefix := filepath.Join(dir, "page")
	cmd := exec.CommandContext(ctx, "pdftoppm", "-png", "-r", "140", "-scale-to", "2000", inPath, prefix)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, nil, fmt.Errorf("PDF 转图片失败：%s", strings.TrimSpace(string(out)))
	}
	matches, _ := filepath.Glob(prefix + "-*.png")
	if len(matches) == 0 {
		return nil, nil, errors.New("PDF 没有可渲染的页面")
	}
	sort.Slice(matches, func(i, j int) bool {
		ni := regexp.MustCompile(`\d+`).FindAllString(matches[i], -1)
		nj := regexp.MustCompile(`\d+`).FindAllString(matches[j], -1)
		if len(ni) == 0 || len(nj) == 0 {
			return matches[i] < matches[j]
		}
		a, _ := strconv.Atoi(ni[len(ni)-1])
		b, _ := strconv.Atoi(nj[len(nj)-1])
		return a < b
	})
	if len(matches) > examMaxPDFPages {
		return nil, nil, fmt.Errorf("PDF 超过 %d 页，请拆分后分批上传", examMaxPDFPages)
	}
	base := strings.TrimSuffix(filepath.Base(baseName), filepath.Ext(baseName))
	pages := make([][]byte, 0, len(matches))
	names := make([]string, 0, len(matches))
	for i, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			return nil, nil, err
		}
		pages = append(pages, b)
		names = append(names, fmt.Sprintf("%s-第%d页.png", base, i+1))
	}
	return pages, names, nil
}

// ---------- 智能合卷 ----------

type examPageIdentity struct {
	StudentName string `json:"student_name"`
	StudentNo   string `json:"student_no"`
	PageNo      int    `json:"page_no"`
	PageTotal   int    `json:"page_total"`
}

const systemExamPageIdentify = `你是答题卡页面识别器。看这一页答题卡/试卷，提取页眉页脚里的学生身份与页码信息。
只输出一个 JSON 对象，不要解释：
{"student_name":"学生姓名，看不清就留空","student_no":"学号/考号，没有就留空","page_no":页码数字没有就0,"page_total":总页数数字没有就0}
不要猜姓名；如果只有文件名没有卷面姓名，留空。`

func (a *API) identifyExamPage(u store.User, f store.FileRow) (examPageIdentity, error) {
	data, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "files", f.RelPath))
	if err != nil {
		return examPageIdentity{}, err
	}
	dataURL := "data:" + mimeForImage(f.Name) + ";base64," + base64Encode(data)
	content, err := a.examVisionSimpleCall(u, systemExamPageIdentify, "请识别这一页答题卡的学生姓名、学号与页码。", []string{dataURL}, "exam-page-identify")
	if err != nil {
		return examPageIdentity{}, err
	}
	var id examPageIdentity
	if err := json.Unmarshal([]byte(extractJSONObject(content)), &id); err != nil {
		return examPageIdentity{}, err
	}
	id.StudentName = truncRunes(strings.TrimSpace(id.StudentName), 30)
	id.StudentNo = truncRunes(strings.TrimSpace(id.StudentNo), 30)
	return id, nil
}

// handleExamAutoGroup：识别拆页后的姓名/学号/页码，同一学生的多页自动合并为一份。
func (a *API) handleExamAutoGroup(w http.ResponseWriter, r *http.Request, u store.User) {
	b, ok := a.examBatch(w, r, u)
	if !ok {
		return
	}
	if job, _ := a.st.ActiveExamJob(b.ID); job != nil {
		writeErr(w, 409, "正在批改中，请等这一轮结束再合卷")
		return
	}
	papers, err := a.st.ListExamPapers(u.ID, b.ID)
	if err != nil {
		writeErr(w, 500, "读取试卷失败")
		return
	}
	if len(papers) == 0 {
		writeErr(w, 400, "还没有上传答题卡")
		return
	}
	for _, p := range papers {
		if p.Status == examStatusDone {
			writeErr(w, 409, "已有批改结果，合卷会改变试卷归属；请先新建任务或删除批改结果再合卷")
			return
		}
	}
	am, err := a.resolveExamModel(u, b.Model)
	if err != nil || !am.Vision {
		writeErr(w, 400, "当前模型不支持看原图，无法自动识别姓名合卷；可手动修改姓名后再批改。")
		return
	}
	type identResult struct {
		idx int
		id  examPageIdentity
		err error
	}
	results := make([]identResult, len(papers))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i := range papers {
		if len(papers[i].Pages) > 1 {
			results[i] = identResult{idx: i}
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			fid := papers[i].FileID
			if len(papers[i].Pages) > 0 {
				fid = papers[i].Pages[0].FileID
			}
			f, ferr := a.st.GetFile(u.ID, fid)
			if ferr != nil || f.Kind != "image" {
				results[i] = identResult{idx: i, err: errors.New("不是图片页")}
				return
			}
			id, ierr := a.identifyExamPage(u, f)
			results[i] = identResult{idx: i, id: id, err: ierr}
		}(i)
	}
	wg.Wait()

	type group struct {
		key        string
		name, no   string
		pageNums   []int
		pageTotals []int
		paperIdx   []int
	}
	groups := []*group{}
	byKey := map[string]*group{}
	lastKey := ""
	for i, p := range papers {
		if len(p.Pages) > 1 {
			key := fmt.Sprintf("existing:%s", p.ID)
			g := &group{key: key, name: p.StudentName, no: p.StudentNo, paperIdx: []int{i}}
			groups = append(groups, g)
			byKey[key] = g
			lastKey = key
			continue
		}
		id := results[i].id
		key := ""
		if strings.TrimSpace(id.StudentNo) != "" {
			key = "no:" + normalizeStudentNo(id.StudentNo)
		} else if normalizePersonName(id.StudentName) != "" {
			key = "name:" + normalizePersonName(id.StudentName)
		} else if id.PageNo > 1 && lastKey != "" && !strings.HasPrefix(lastKey, "existing:") {
			key = lastKey
		}
		if key == "" {
			g := &group{key: fmt.Sprintf("single:%s", p.ID), name: p.StudentName, no: p.StudentNo, paperIdx: []int{i}, pageNums: []int{id.PageNo}, pageTotals: []int{id.PageTotal}}
			groups = append(groups, g)
			byKey[g.key] = g
			continue
		}
		g := byKey[key]
		if g == nil {
			g = &group{key: key, name: id.StudentName, no: id.StudentNo}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.paperIdx = append(g.paperIdx, i)
		g.pageNums = append(g.pageNums, id.PageNo)
		g.pageTotals = append(g.pageTotals, id.PageTotal)
		if g.name == "" {
			g.name = id.StudentName
		}
		if g.no == "" {
			g.no = id.StudentNo
		}
		lastKey = key
	}

	merged := 0
	warnings := []string{}
	// 删除被合并掉的重复记录，保留第一份并写入所有页面。
	for _, g := range groups {
		if len(g.paperIdx) <= 1 {
			p := &papers[g.paperIdx[0]]
			changed := false
			if g.name != "" && (p.StudentName == "" || strings.HasPrefix(p.StudentName, "第")) {
				p.StudentName = g.name
				changed = true
			}
			if g.no != "" && p.StudentNo == "" {
				p.StudentNo = g.no
				changed = true
			}
			if len(g.pageTotals) > 0 && g.pageTotals[0] > 1 {
				warnings = append(warnings, fmt.Sprintf("%s 识别为第 %d 页/共 %d 页，可能缺页", displayName(*p), g.pageNums[0], g.pageTotals[0]))
			}
			if changed {
				_ = a.st.UpdateExamPaper(u.ID, *p)
			}
			continue
		}
		order := make([]int, 0, len(g.paperIdx))
		for k := range g.paperIdx {
			order = append(order, k)
		}
		sort.SliceStable(order, func(x, y int) bool {
			px, py := g.pageNums[x], g.pageNums[y]
			if px > 0 && py > 0 && px != py {
				return px < py
			}
			return g.paperIdx[x] < g.paperIdx[y]
		})
		first := &papers[g.paperIdx[0]]
		pages := []store.ExamPage{}
		seenPage := map[int]bool{}
		maxTotal := 0
		for _, k := range order {
			pi := g.paperIdx[k]
			pp := papers[pi]
			if g.pageNums[k] > 0 {
				if seenPage[g.pageNums[k]] {
					warnings = append(warnings, fmt.Sprintf("%s 识别到重复的第 %d 页，请检查是否重拍", displayName(pp), g.pageNums[k]))
				}
				seenPage[g.pageNums[k]] = true
			}
			if g.pageTotals[k] > maxTotal {
				maxTotal = g.pageTotals[k]
			}
			if len(pp.Pages) > 0 {
				pages = append(pages, pp.Pages...)
			} else {
				pages = append(pages, store.ExamPage{FileID: pp.FileID, Name: pp.FileName})
			}
		}
		if maxTotal > len(pages) {
			warnings = append(warnings, fmt.Sprintf("%s 识别共 %d 页，只合并到 %d 页，可能缺页", displayName(*first), maxTotal, len(pages)))
		}
		if g.no != "" {
			first.StudentNo = g.no
		}
		if g.name != "" {
			first.StudentName = g.name
		} else if first.StudentName == "" {
			first.StudentName = "未识别姓名-" + first.ID[:4]
		}
		first.Pages = pages
		first.FileID = pages[0].FileID
		first.FileName = pages[0].Name
		_ = a.st.UpdateExamPaper(u.ID, *first)
		for _, k := range order {
			pi := g.paperIdx[k]
			if pi == g.paperIdx[0] {
				continue
			}
			_ = a.st.DeleteExamPaper(u.ID, papers[pi].ID)
		}
		merged += len(g.paperIdx) - 1
	}
	_ = a.refreshExamBatchStatus(u.ID, b.ID)
	updated, _ := a.st.ListExamPapers(u.ID, b.ID)
	writeJSON(w, 200, map[string]any{"ok": true, "merged": merged, "warnings": warnings, "papers": updated})
}

func displayName(p store.ExamPaper) string {
	if strings.TrimSpace(p.StudentName) != "" {
		return p.StudentName
	}
	if strings.TrimSpace(p.FileName) != "" {
		return p.FileName
	}
	return "未命名试卷"
}

func base64Encode(b []byte) string {
	return base64.StdEncoding.EncodeToString(b)
}
