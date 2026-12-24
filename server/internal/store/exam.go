package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ExamQuestion 是一道题的评分依据：标准答案 + 评分细则。
type ExamQuestion struct {
	ID        string  `json:"id"`
	No        string  `json:"no"`
	Title     string  `json:"title"`
	Type      string  `json:"type"`
	Knowledge string  `json:"knowledge,omitempty"`
	MaxScore  float64 `json:"max_score"`
	Answer    string  `json:"answer"`
	Rubric    string  `json:"rubric"`
}

// ExamPointHit 是主观题采分点命中情况。
type ExamPointHit struct {
	Point string  `json:"point"`
	Hit   bool    `json:"hit"`
	Score float64 `json:"score"`
	Note  string  `json:"note,omitempty"`
}

// ExamItem 是单题批改结果。
type ExamItem struct {
	QuestionID    string         `json:"question_id"`
	No            string         `json:"no"`
	Score         float64        `json:"score"`
	MaxScore      float64        `json:"max_score"`
	Reason        string         `json:"reason"`
	Evidence      string         `json:"evidence"`
	StudentAnswer string         `json:"student_answer,omitempty"`
	Objective     bool           `json:"objective,omitempty"`
	PointHits     []ExamPointHit `json:"point_hits,omitempty"`
	Confidence    float64        `json:"confidence"`
	Flag          string         `json:"flag,omitempty"`
	PageIndex     int            `json:"page_index,omitempty"`  // 0 开始的答题卡页码
	BBox          []float64      `json:"bbox,omitempty"`        // 归一化题区坐标 [x1,y1,x2,y2]，范围 0-1000
	BBoxStatus    string         `json:"bbox_status,omitempty"` // ai | confirmed | manual
}

// ExamAnnotation 是老师画在整卷上的红笔批注（勾/叉/文字/手写线），坐标均为 0-1000 归一化值。
type ExamAnnotation struct {
	ID        string    `json:"id"`
	PageIndex int       `json:"page_index"`
	Type      string    `json:"type"` // check | cross | text | ink
	X         float64   `json:"x,omitempty"`
	Y         float64   `json:"y,omitempty"`
	Text      string    `json:"text,omitempty"`
	Color     string    `json:"color,omitempty"`  // red | amber | blue | green
	Points    []float64 `json:"points,omitempty"` // ink 折线点 [x1,y1,x2,y2...]，0-1000
}

// ExamResult 是一份答题卡的完整批改结果，可被教师复核修订。
type ExamResult struct {
	Items         []ExamItem       `json:"items"`
	TotalScore    float64          `json:"total_score"`
	RawScore      float64          `json:"raw_score,omitempty"`
	AdjustScore   float64          `json:"adjust_score,omitempty"`
	AdjustReason  string           `json:"adjust_reason,omitempty"`
	SpecialStatus string           `json:"special_status,omitempty"` // "" | absent | deferred | invalid
	Confidence    float64          `json:"confidence"`
	Feedback      string           `json:"feedback"`
	Grade         string           `json:"grade,omitempty"`
	StudentName   string           `json:"student_name,omitempty"`
	StudentNo     string           `json:"student_no,omitempty"`
	Strengths     []string         `json:"strengths,omitempty"`
	Improvements  []string         `json:"improvements,omitempty"`
	Flags         []string         `json:"flags,omitempty"`
	Reviewed      bool             `json:"reviewed"`
	TeacherNote   string           `json:"teacher_note,omitempty"`
	Model         string           `json:"model,omitempty"`
	Vision        bool             `json:"vision,omitempty"`
	DoubleChecked bool             `json:"double_checked,omitempty"`
	EngineVersion string           `json:"engine_version,omitempty"`
	Annotations   []ExamAnnotation `json:"annotations,omitempty"`
}

// ExamBatch 是一次考试/班级的批改任务。
type ExamBatch struct {
	ID              string              `json:"id"`
	UserID          int64               `json:"user_id,omitempty"`
	Title           string              `json:"title"`
	Subject         string              `json:"subject"`
	Grade           string              `json:"grade"`
	ClassName       string              `json:"class_name"`
	Preset          string              `json:"preset"`
	Model           string              `json:"model,omitempty"`
	Instructions    string              `json:"instructions,omitempty"`
	SubjectTemplate string              `json:"subject_template,omitempty"`
	Questions       []ExamQuestion      `json:"questions"`
	TotalScore      float64             `json:"total_score"`
	Status          string              `json:"status"`
	PaperCount      int                 `json:"paper_count"`
	DoneCount       int                 `json:"done_count"`
	ErrorCount      int                 `json:"error_count"`
	Roster          []ExamRosterStudent `json:"roster,omitempty"`
	Anonymous       bool                `json:"anonymous"`
	PassLine        float64             `json:"pass_line"`
	ExcellentLine   float64             `json:"excellent_line"`
	GradeBands      []ExamGradeBand     `json:"grade_bands,omitempty"`
	RetentionDays   int                 `json:"retention_days"`
	ReviewDeadline  int64               `json:"review_deadline,omitempty"` // 0 表示不设复核截止时间
	Watermark       bool                `json:"watermark"`
	CreatedAt       int64               `json:"created_at"`
	UpdatedAt       int64               `json:"updated_at"`
}

type ExamRosterStudent struct {
	StudentNo string `json:"student_no"`
	Name      string `json:"name"`
}

type ExamGradeBand struct {
	Label   string  `json:"label"`
	MinRate float64 `json:"min_rate"`
}

type ExamPage struct {
	FileID string `json:"file_id"`
	Name   string `json:"name"`
}

// ExamPageQuality 是单页答题卡的图像质量检测结果（服务端预处理后得到）。
type ExamPageQuality struct {
	Page       int      `json:"page,omitempty"`
	Score      int      `json:"score"`
	Level      string   `json:"level"` // good | fair | poor
	Warnings   []string `json:"warnings,omitempty"`
	Width      int      `json:"width,omitempty"`
	Height     int      `json:"height,omitempty"`
	Blur       float64  `json:"blur,omitempty"`
	Skew       float64  `json:"skew,omitempty"`
	Brightness float64  `json:"brightness,omitempty"`
	Contrast   float64  `json:"contrast,omitempty"`
	Corrected  bool     `json:"corrected,omitempty"`
	Cropped    bool     `json:"cropped,omitempty"`
}

// ExamQuality 是一份试卷（可能多页）的图像质量汇总。
type ExamQuality struct {
	Score    int               `json:"score"`
	Level    string            `json:"level"`
	Warnings []string          `json:"warnings,omitempty"`
	Pages    []ExamPageQuality `json:"pages,omitempty"`
}

// ExamPaper 是一名学生的一份答题卡。
type ExamPaper struct {
	ID          string       `json:"id"`
	BatchID     string       `json:"batch_id"`
	UserID      int64        `json:"user_id,omitempty"`
	StudentName string       `json:"student_name"`
	StudentNo   string       `json:"student_no"`
	FileID      string       `json:"file_id"`
	FileName    string       `json:"file_name"`
	FileHash    string       `json:"file_hash,omitempty"`
	Pages       []ExamPage   `json:"pages,omitempty"`
	Status      string       `json:"status"` // pending | ocr | grading | done | error
	OCRText     string       `json:"ocr_text"`
	Quality     *ExamQuality `json:"quality,omitempty"`
	Result      *ExamResult  `json:"result,omitempty"`
	TotalScore  float64      `json:"total_score"`
	Confidence  float64      `json:"confidence"`
	Error       string       `json:"error,omitempty"`
	CreatedAt   int64        `json:"created_at"`
	UpdatedAt   int64        `json:"updated_at"`
}

// ExamJob 是持久化的批量批改任务。
type ExamJob struct {
	ID            string   `json:"id"`
	BatchID       string   `json:"batch_id"`
	UserID        int64    `json:"user_id,omitempty"`
	Kind          string   `json:"kind"` // grade | partial
	PaperIDs      []string `json:"paper_ids,omitempty"`
	QuestionIDs   []string `json:"question_ids,omitempty"`
	Model         string   `json:"model,omitempty"`
	RedoOCR       bool     `json:"redo_ocr,omitempty"`
	Status        string   `json:"status"` // queued | running | done | canceled | error
	Total         int      `json:"total"`
	Done          int      `json:"done"`
	ErrorCount    int      `json:"error_count"`
	CancelRequest bool     `json:"cancel_requested,omitempty"`
	Message       string   `json:"message,omitempty"`
	CreatedAt     int64    `json:"created_at"`
	UpdatedAt     int64    `json:"updated_at"`
}

// ExamAudit 记录复核、改分、批量改分等修改，支持撤销。
type ExamAudit struct {
	ID           string `json:"id"`
	PaperID      string `json:"paper_id"`
	BatchID      string `json:"batch_id"`
	UserID       int64  `json:"user_id,omitempty"`
	Action       string `json:"action"`
	Detail       string `json:"detail"`
	BeforeResult string `json:"before_result,omitempty"`
	AfterResult  string `json:"after_result,omitempty"`
	Undone       bool   `json:"undone"`
	CreatedAt    int64  `json:"created_at"`
}

// ExamShare 是家长版反馈的公开只读链接（可设过期时间）。
type ExamShare struct {
	ID        string `json:"id"`
	UserID    int64  `json:"-"`
	PaperID   string `json:"paper_id"`
	ExpiresAt int64  `json:"expires_at"`
	Revoked   bool   `json:"-"`
	CreatedAt int64  `json:"created_at"`
}

func (s *Store) migrateExam() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS exam_batches(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, title TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '', grade TEXT NOT NULL DEFAULT '', class_name TEXT NOT NULL DEFAULT '',
  preset TEXT NOT NULL DEFAULT 'standard',
  model TEXT NOT NULL DEFAULT '', instructions TEXT NOT NULL DEFAULT '',
  questions TEXT NOT NULL DEFAULT '[]', total_score REAL NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'draft', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_batches_user ON exam_batches(user_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS exam_papers(
  id TEXT PRIMARY KEY, batch_id TEXT NOT NULL, user_id INTEGER NOT NULL,
  student_name TEXT NOT NULL DEFAULT '', student_no TEXT NOT NULL DEFAULT '',
  file_id TEXT NOT NULL DEFAULT '', file_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending', ocr_text TEXT NOT NULL DEFAULT '',
  result TEXT NOT NULL DEFAULT '', total_score REAL NOT NULL DEFAULT 0,
  confidence REAL NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_papers_batch ON exam_papers(batch_id, created_at);
CREATE INDEX IF NOT EXISTS idx_exam_papers_user ON exam_papers(user_id, created_at);
CREATE TABLE IF NOT EXISTS exam_jobs(
  id TEXT PRIMARY KEY, batch_id TEXT NOT NULL, user_id INTEGER NOT NULL,
  kind TEXT NOT NULL DEFAULT 'grade', paper_ids TEXT NOT NULL DEFAULT '[]',
  question_ids TEXT NOT NULL DEFAULT '[]', model TEXT NOT NULL DEFAULT '',
  redo_ocr INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'queued',
  total INTEGER NOT NULL DEFAULT 0, done INTEGER NOT NULL DEFAULT 0,
  error_count INTEGER NOT NULL DEFAULT 0, cancel_requested INTEGER NOT NULL DEFAULT 0,
  message TEXT NOT NULL DEFAULT '', created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_jobs_batch ON exam_jobs(batch_id, created_at DESC);
CREATE TABLE IF NOT EXISTS exam_audits(
  id TEXT PRIMARY KEY, paper_id TEXT NOT NULL, batch_id TEXT NOT NULL, user_id INTEGER NOT NULL,
  action TEXT NOT NULL DEFAULT '', detail TEXT NOT NULL DEFAULT '',
  before_result TEXT NOT NULL DEFAULT '', after_result TEXT NOT NULL DEFAULT '',
  undone INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_audits_paper ON exam_audits(paper_id, created_at DESC);
CREATE TABLE IF NOT EXISTS exam_question_banks(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, name TEXT NOT NULL DEFAULT '',
  subject TEXT NOT NULL DEFAULT '', grade TEXT NOT NULL DEFAULT '',
  preset TEXT NOT NULL DEFAULT 'standard', instructions TEXT NOT NULL DEFAULT '',
  subject_template TEXT NOT NULL DEFAULT 'general', questions TEXT NOT NULL DEFAULT '[]',
  total_score REAL NOT NULL DEFAULT 0, pass_line REAL NOT NULL DEFAULT 60,
  excellent_line REAL NOT NULL DEFAULT 85, grade_bands TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_question_banks_user ON exam_question_banks(user_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS exam_shares(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, paper_id TEXT NOT NULL,
  expires_at INTEGER NOT NULL, revoked INTEGER NOT NULL DEFAULT 0, created_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_exam_shares_paper ON exam_shares(user_id, paper_id, created_at DESC);
CREATE TABLE IF NOT EXISTS exam_reminders(
  id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER NOT NULL, batch_id TEXT NOT NULL,
  kind TEXT NOT NULL, ref TEXT NOT NULL, sent_at INTEGER NOT NULL,
  UNIQUE(batch_id, kind, ref));
`)
	for _, stmt := range []string{
		`ALTER TABLE exam_batches ADD COLUMN preset TEXT NOT NULL DEFAULT 'standard'`,
		`ALTER TABLE exam_batches ADD COLUMN roster TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE exam_batches ADD COLUMN anonymous INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE exam_batches ADD COLUMN pass_line REAL NOT NULL DEFAULT 60`,
		`ALTER TABLE exam_batches ADD COLUMN excellent_line REAL NOT NULL DEFAULT 85`,
		`ALTER TABLE exam_batches ADD COLUMN grade_bands TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE exam_batches ADD COLUMN subject_template TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE exam_batches ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 30`,
		`ALTER TABLE exam_batches ADD COLUMN watermark INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE exam_batches ADD COLUMN review_deadline INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE exam_papers ADD COLUMN pages TEXT NOT NULL DEFAULT '[]'`,
		`ALTER TABLE exam_papers ADD COLUMN file_hash TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE exam_papers ADD COLUMN quality TEXT NOT NULL DEFAULT ''`,
	} {
		_, _ = s.db.Exec(stmt)
	}
	return err
}

func (s *Store) CreateExamBatch(b ExamBatch) (ExamBatch, error) {
	now := time.Now().Unix()
	if b.ID == "" {
		b.ID = NewID()[:16]
	}
	if b.CreatedAt == 0 {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	if b.Status == "" {
		b.Status = "draft"
	}
	if b.Preset == "" {
		b.Preset = "standard"
	}
	if b.Questions == nil {
		b.Questions = []ExamQuestion{}
	}
	if b.Roster == nil {
		b.Roster = []ExamRosterStudent{}
	}
	if b.PassLine <= 0 {
		b.PassLine = 60
	}
	if b.ExcellentLine <= 0 {
		b.ExcellentLine = 85
	}
	if b.RetentionDays <= 0 {
		b.RetentionDays = 30
	}
	qj, _ := json.Marshal(b.Questions)
	rj, _ := json.Marshal(b.Roster)
	bj, _ := json.Marshal(b.GradeBands)
	_, err := s.db.Exec(`INSERT INTO exam_batches(id,user_id,title,subject,grade,class_name,preset,model,instructions,subject_template,questions,total_score,status,roster,anonymous,pass_line,excellent_line,grade_bands,retention_days,review_deadline,watermark,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, b.ID, b.UserID, b.Title, b.Subject, b.Grade, b.ClassName, b.Preset, b.Model, b.Instructions, b.SubjectTemplate, string(qj), b.TotalScore, b.Status, string(rj), boolInt(b.Anonymous), b.PassLine, b.ExcellentLine, string(bj), b.RetentionDays, b.ReviewDeadline, boolInt(b.Watermark), b.CreatedAt, b.UpdatedAt)
	return b, err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Store) UpdateExamBatch(userID int64, b ExamBatch) error {
	qj, _ := json.Marshal(b.Questions)
	rj, _ := json.Marshal(b.Roster)
	bj, _ := json.Marshal(b.GradeBands)
	now := time.Now().Unix()
	_, err := s.db.Exec(`UPDATE exam_batches SET title=?,subject=?,grade=?,class_name=?,preset=?,model=?,instructions=?,subject_template=?,questions=?,total_score=?,roster=?,anonymous=?,pass_line=?,excellent_line=?,grade_bands=?,retention_days=?,review_deadline=?,watermark=?,updated_at=? WHERE id=? AND user_id=?`,
		b.Title, b.Subject, b.Grade, b.ClassName, b.Preset, b.Model, b.Instructions, b.SubjectTemplate, string(qj), b.TotalScore, string(rj), boolInt(b.Anonymous), b.PassLine, b.ExcellentLine, string(bj), b.RetentionDays, b.ReviewDeadline, boolInt(b.Watermark), now, b.ID, userID)
	return err
}

func (s *Store) SetExamBatchStatus(userID int64, id, status string) error {
	_, err := s.db.Exec(`UPDATE exam_batches SET status=?,updated_at=? WHERE id=? AND user_id=?`, status, time.Now().Unix(), id, userID)
	return err
}

func (s *Store) scanExamBatch(sc interface{ Scan(...any) error }) (ExamBatch, error) {
	var b ExamBatch
	var qj, rj, bj string
	var anon, wm int
	err := sc.Scan(&b.ID, &b.UserID, &b.Title, &b.Subject, &b.Grade, &b.ClassName, &b.Preset, &b.Model, &b.Instructions, &b.SubjectTemplate, &qj, &b.TotalScore, &b.Status, &rj, &anon, &b.PassLine, &b.ExcellentLine, &bj, &b.RetentionDays, &b.ReviewDeadline, &wm, &b.CreatedAt, &b.UpdatedAt, &b.PaperCount, &b.DoneCount, &b.ErrorCount)
	if err != nil {
		return b, err
	}
	_ = json.Unmarshal([]byte(qj), &b.Questions)
	if b.Questions == nil {
		b.Questions = []ExamQuestion{}
	}
	_ = json.Unmarshal([]byte(rj), &b.Roster)
	if b.Roster == nil {
		b.Roster = []ExamRosterStudent{}
	}
	_ = json.Unmarshal([]byte(bj), &b.GradeBands)
	b.Anonymous = anon != 0
	b.Watermark = wm != 0
	if b.PassLine <= 0 {
		b.PassLine = 60
	}
	if b.ExcellentLine <= 0 {
		b.ExcellentLine = 85
	}
	if b.RetentionDays <= 0 {
		b.RetentionDays = 30
	}
	return b, nil
}

const examBatchSelect = `SELECT b.id,b.user_id,b.title,b.subject,b.grade,b.class_name,b.preset,b.model,b.instructions,b.subject_template,b.questions,b.total_score,b.status,b.roster,b.anonymous,b.pass_line,b.excellent_line,b.grade_bands,b.retention_days,b.review_deadline,b.watermark,b.created_at,b.updated_at,
 (SELECT COUNT(*) FROM exam_papers p WHERE p.batch_id=b.id) AS paper_count,
 (SELECT COUNT(*) FROM exam_papers p WHERE p.batch_id=b.id AND p.status='done') AS done_count,
 (SELECT COUNT(*) FROM exam_papers p WHERE p.batch_id=b.id AND p.status='error') AS error_count
 FROM exam_batches b`

func (s *Store) ListExamBatches(userID int64, limit int) ([]ExamBatch, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.Query(examBatchSelect+` WHERE b.user_id=? ORDER BY b.updated_at DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamBatch{}
	for rows.Next() {
		b, err := s.scanExamBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetExamBatch(userID int64, id string) (ExamBatch, error) {
	row := s.db.QueryRow(examBatchSelect+` WHERE b.id=? AND b.user_id=?`, id, userID)
	return s.scanExamBatch(row)
}

func (s *Store) DeleteExamBatch(userID int64, id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM exam_jobs WHERE batch_id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM exam_audits WHERE batch_id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM exam_shares WHERE user_id=? AND paper_id IN (SELECT id FROM exam_papers WHERE batch_id=? AND user_id=?)`, userID, id, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM exam_papers WHERE batch_id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM exam_batches WHERE id=? AND user_id=?`, id, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) AddExamPaper(p ExamPaper) (ExamPaper, error) {
	now := time.Now().Unix()
	if p.ID == "" {
		p.ID = NewID()[:16]
	}
	if p.Status == "" {
		p.Status = "pending"
	}
	p.CreatedAt = now
	p.UpdatedAt = now
	pj, _ := json.Marshal(p.Pages)
	qj := ""
	if p.Quality != nil {
		qb, _ := json.Marshal(p.Quality)
		qj = string(qb)
	}
	_, err := s.db.Exec(`INSERT INTO exam_papers(id,batch_id,user_id,student_name,student_no,file_id,file_name,file_hash,pages,status,ocr_text,quality,result,total_score,confidence,error,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.ID, p.BatchID, p.UserID, p.StudentName, p.StudentNo, p.FileID, p.FileName, p.FileHash, string(pj), p.Status, p.OCRText, qj, "", p.TotalScore, p.Confidence, p.Error, p.CreatedAt, p.UpdatedAt)
	return p, err
}

func (s *Store) scanExamPaper(sc interface{ Scan(...any) error }) (ExamPaper, error) {
	var p ExamPaper
	var rj, pj, qj string
	err := sc.Scan(&p.ID, &p.BatchID, &p.UserID, &p.StudentName, &p.StudentNo, &p.FileID, &p.FileName, &p.FileHash, &pj, &p.Status, &p.OCRText, &qj, &rj, &p.TotalScore, &p.Confidence, &p.Error, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return p, err
	}
	if qj != "" {
		var q ExamQuality
		if json.Unmarshal([]byte(qj), &q) == nil {
			p.Quality = &q
		}
	}
	if rj != "" {
		var r ExamResult
		if json.Unmarshal([]byte(rj), &r) == nil {
			p.Result = &r
		}
	}
	_ = json.Unmarshal([]byte(pj), &p.Pages)
	if len(p.Pages) == 0 && p.FileID != "" {
		p.Pages = []ExamPage{{FileID: p.FileID, Name: p.FileName}}
	}
	return p, nil
}

const examPaperCols = `id,batch_id,user_id,student_name,student_no,file_id,file_name,file_hash,pages,status,ocr_text,quality,result,total_score,confidence,error,created_at,updated_at`

func (s *Store) ListExamPapers(userID int64, batchID string) ([]ExamPaper, error) {
	rows, err := s.db.Query(`SELECT `+examPaperCols+` FROM exam_papers WHERE user_id=? AND batch_id=? ORDER BY created_at ASC, id ASC`, userID, batchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamPaper{}
	for rows.Next() {
		p, err := s.scanExamPaper(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListAllExamPapers 供后台清理任务跨用户检查保留期。
func (s *Store) ListAllExamPapers() ([]ExamPaper, error) {
	rows, err := s.db.Query(`SELECT ` + examPaperCols + ` FROM exam_papers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamPaper{}
	for rows.Next() {
		p, err := s.scanExamPaper(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetExamPaper(userID int64, id string) (ExamPaper, error) {
	row := s.db.QueryRow(`SELECT `+examPaperCols+` FROM exam_papers WHERE id=? AND user_id=?`, id, userID)
	return s.scanExamPaper(row)
}

func (s *Store) UpdateExamPaper(userID int64, p ExamPaper) error {
	rj := ""
	if p.Result != nil {
		b, _ := json.Marshal(p.Result)
		rj = string(b)
	}
	pj, _ := json.Marshal(p.Pages)
	qj := ""
	if p.Quality != nil {
		qb, _ := json.Marshal(p.Quality)
		qj = string(qb)
	}
	_, err := s.db.Exec(`UPDATE exam_papers SET student_name=?,student_no=?,file_id=?,file_name=?,file_hash=?,pages=?,status=?,ocr_text=?,quality=?,result=?,total_score=?,confidence=?,error=?,updated_at=? WHERE id=? AND user_id=?`,
		p.StudentName, p.StudentNo, p.FileID, p.FileName, p.FileHash, string(pj), p.Status, p.OCRText, qj, rj, p.TotalScore, p.Confidence, p.Error, time.Now().Unix(), p.ID, userID)
	return err
}

func (s *Store) DeleteExamPaper(userID int64, id string) error {
	_, _ = s.db.Exec(`DELETE FROM exam_audits WHERE paper_id=? AND user_id=?`, id, userID)
	_, err := s.db.Exec(`DELETE FROM exam_papers WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ---------- 批改任务队列 ----------

func (s *Store) CreateExamJob(j ExamJob) (ExamJob, error) {
	now := time.Now().Unix()
	if j.ID == "" {
		j.ID = NewID()[:16]
	}
	if j.Status == "" {
		j.Status = "queued"
	}
	if j.Kind == "" {
		j.Kind = "grade"
	}
	j.CreatedAt, j.UpdatedAt = now, now
	pids, _ := json.Marshal(j.PaperIDs)
	qids, _ := json.Marshal(j.QuestionIDs)
	_, err := s.db.Exec(`INSERT INTO exam_jobs(id,batch_id,user_id,kind,paper_ids,question_ids,model,redo_ocr,status,total,done,error_count,cancel_requested,message,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, j.ID, j.BatchID, j.UserID, j.Kind, string(pids), string(qids), j.Model, boolInt(j.RedoOCR), j.Status, j.Total, j.Done, j.ErrorCount, 0, j.Message, j.CreatedAt, j.UpdatedAt)
	return j, err
}

func (s *Store) scanExamJob(sc interface{ Scan(...any) error }) (ExamJob, error) {
	var j ExamJob
	var pids, qids string
	var redo, cancel int
	err := sc.Scan(&j.ID, &j.BatchID, &j.UserID, &j.Kind, &pids, &qids, &j.Model, &redo, &j.Status, &j.Total, &j.Done, &j.ErrorCount, &cancel, &j.Message, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return j, err
	}
	_ = json.Unmarshal([]byte(pids), &j.PaperIDs)
	_ = json.Unmarshal([]byte(qids), &j.QuestionIDs)
	j.RedoOCR = redo != 0
	j.CancelRequest = cancel != 0
	return j, nil
}

const examJobCols = `id,batch_id,user_id,kind,paper_ids,question_ids,model,redo_ocr,status,total,done,error_count,cancel_requested,message,created_at,updated_at`

func (s *Store) UpdateExamJob(j ExamJob) error {
	pids, _ := json.Marshal(j.PaperIDs)
	qids, _ := json.Marshal(j.QuestionIDs)
	_, err := s.db.Exec(`UPDATE exam_jobs SET paper_ids=?,question_ids=?,model=?,redo_ocr=?,status=?,total=?,done=?,error_count=?,cancel_requested=?,message=?,updated_at=? WHERE id=?`,
		string(pids), string(qids), j.Model, boolInt(j.RedoOCR), j.Status, j.Total, j.Done, j.ErrorCount, boolInt(j.CancelRequest), j.Message, time.Now().Unix(), j.ID)
	return err
}

func (s *Store) GetExamJob(id string) (ExamJob, error) {
	row := s.db.QueryRow(`SELECT `+examJobCols+` FROM exam_jobs WHERE id=?`, id)
	return s.scanExamJob(row)
}

func (s *Store) ActiveExamJob(batchID string) (*ExamJob, error) {
	row := s.db.QueryRow(`SELECT `+examJobCols+` FROM exam_jobs WHERE batch_id=? AND status IN ('queued','running') ORDER BY created_at DESC LIMIT 1`, batchID)
	j, err := s.scanExamJob(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) ListExamJobs(batchID string, limit int) ([]ExamJob, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.Query(`SELECT `+examJobCols+` FROM exam_jobs WHERE batch_id=? ORDER BY created_at DESC LIMIT ?`, batchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamJob{}
	for rows.Next() {
		j, err := s.scanExamJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) ListPendingExamJobs() ([]ExamJob, error) {
	rows, err := s.db.Query(`SELECT ` + examJobCols + ` FROM exam_jobs WHERE status IN ('queued','running') ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamJob{}
	for rows.Next() {
		j, err := s.scanExamJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) CancelExamJob(id string) error {
	_, err := s.db.Exec(`UPDATE exam_jobs SET cancel_requested=1,updated_at=? WHERE id=?`, time.Now().Unix(), id)
	return err
}

func (s *Store) SetExamJobStatus(id, status, message string) error {
	_, err := s.db.Exec(`UPDATE exam_jobs SET status=?,message=?,updated_at=? WHERE id=?`, status, message, time.Now().Unix(), id)
	return err
}

// ---------- 修改审计与撤销 ----------

func (s *Store) AddExamAudit(a ExamAudit) (ExamAudit, error) {
	now := time.Now().Unix()
	if a.ID == "" {
		a.ID = NewID()[:16]
	}
	_, err := s.db.Exec(`INSERT INTO exam_audits(id,paper_id,batch_id,user_id,action,detail,before_result,after_result,undone,created_at)
VALUES(?,?,?,?,?,?,?,?,0,?)`, a.ID, a.PaperID, a.BatchID, a.UserID, a.Action, a.Detail, a.BeforeResult, a.AfterResult, now)
	a.CreatedAt = now
	return a, err
}

func (s *Store) ListExamAudits(userID int64, paperID string, limit int) ([]ExamAudit, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.db.Query(`SELECT id,paper_id,batch_id,user_id,action,detail,before_result,after_result,undone,created_at FROM exam_audits WHERE user_id=? AND paper_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, paperID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamAudit{}
	for rows.Next() {
		var a ExamAudit
		var undone int
		if err := rows.Scan(&a.ID, &a.PaperID, &a.BatchID, &a.UserID, &a.Action, &a.Detail, &a.BeforeResult, &a.AfterResult, &undone, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Undone = undone != 0
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) LatestUndoableExamAudit(userID int64, paperID string) (ExamAudit, error) {
	row := s.db.QueryRow(`SELECT id,paper_id,batch_id,user_id,action,detail,before_result,after_result,undone,created_at FROM exam_audits WHERE user_id=? AND paper_id=? AND undone=0 ORDER BY created_at DESC, id DESC LIMIT 1`, userID, paperID)
	var a ExamAudit
	var undone int
	err := row.Scan(&a.ID, &a.PaperID, &a.BatchID, &a.UserID, &a.Action, &a.Detail, &a.BeforeResult, &a.AfterResult, &undone, &a.CreatedAt)
	a.Undone = undone != 0
	return a, err
}

func (s *Store) MarkExamAuditUndone(userID int64, id string) error {
	_, err := s.db.Exec(`UPDATE exam_audits SET undone=1 WHERE id=? AND user_id=?`, id, userID)
	return err
}

// ErrExamNotFound 方便 API 判断记录不存在。
var ErrExamNotFound = sql.ErrNoRows

// ListAllExamBatches 供后台保留期清理遍历全部任务。
func (s *Store) ListAllExamBatches() ([]ExamBatch, error) {
	rows, err := s.db.Query(examBatchSelect)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamBatch{}
	for rows.Next() {
		b, err := s.scanExamBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ExamQuestionBank 是可跨考试/班级复用的教师个人题库模板：保存题型、标准答案、评分细则与规则预设。
type ExamQuestionBank struct {
	ID              string          `json:"id"`
	UserID          int64           `json:"user_id,omitempty"`
	Name            string          `json:"name"`
	Subject         string          `json:"subject"`
	Grade           string          `json:"grade"`
	Preset          string          `json:"preset"`
	Instructions    string          `json:"instructions"`
	SubjectTemplate string          `json:"subject_template"`
	Questions       []ExamQuestion  `json:"questions"`
	TotalScore      float64         `json:"total_score"`
	PassLine        float64         `json:"pass_line"`
	ExcellentLine   float64         `json:"excellent_line"`
	GradeBands      []ExamGradeBand `json:"grade_bands,omitempty"`
	CreatedAt       int64           `json:"created_at"`
	UpdatedAt       int64           `json:"updated_at"`
}

func (s *Store) CreateExamQuestionBank(b ExamQuestionBank) (ExamQuestionBank, error) {
	now := time.Now().Unix()
	if b.ID == "" {
		b.ID = NewID()[:16]
	}
	b.CreatedAt, b.UpdatedAt = now, now
	if b.Questions == nil {
		b.Questions = []ExamQuestion{}
	}
	if b.Preset == "" {
		b.Preset = "standard"
	}
	if b.PassLine <= 0 {
		b.PassLine = 60
	}
	if b.ExcellentLine <= 0 {
		b.ExcellentLine = 85
	}
	qj, _ := json.Marshal(b.Questions)
	bj, _ := json.Marshal(b.GradeBands)
	_, err := s.db.Exec(`INSERT INTO exam_question_banks(id,user_id,name,subject,grade,preset,instructions,subject_template,questions,total_score,pass_line,excellent_line,grade_bands,created_at,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, b.ID, b.UserID, b.Name, b.Subject, b.Grade, b.Preset, b.Instructions, b.SubjectTemplate, string(qj), b.TotalScore, b.PassLine, b.ExcellentLine, string(bj), b.CreatedAt, b.UpdatedAt)
	return b, err
}

func (s *Store) ListExamQuestionBanks(userID int64, limit int) ([]ExamQuestionBank, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,user_id,name,subject,grade,preset,instructions,subject_template,questions,total_score,pass_line,excellent_line,grade_bands,created_at,updated_at FROM exam_question_banks WHERE user_id=? ORDER BY updated_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExamQuestionBank{}
	for rows.Next() {
		var b ExamQuestionBank
		var qj, bj string
		if err := rows.Scan(&b.ID, &b.UserID, &b.Name, &b.Subject, &b.Grade, &b.Preset, &b.Instructions, &b.SubjectTemplate, &qj, &b.TotalScore, &b.PassLine, &b.ExcellentLine, &bj, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(qj), &b.Questions)
		if b.Questions == nil {
			b.Questions = []ExamQuestion{}
		}
		_ = json.Unmarshal([]byte(bj), &b.GradeBands)
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetExamQuestionBank(userID int64, id string) (ExamQuestionBank, error) {
	var b ExamQuestionBank
	var qj, bj string
	err := s.db.QueryRow(`SELECT id,user_id,name,subject,grade,preset,instructions,subject_template,questions,total_score,pass_line,excellent_line,grade_bands,created_at,updated_at FROM exam_question_banks WHERE user_id=? AND id=?`, userID, id).
		Scan(&b.ID, &b.UserID, &b.Name, &b.Subject, &b.Grade, &b.Preset, &b.Instructions, &b.SubjectTemplate, &qj, &b.TotalScore, &b.PassLine, &b.ExcellentLine, &bj, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return b, err
	}
	_ = json.Unmarshal([]byte(qj), &b.Questions)
	if b.Questions == nil {
		b.Questions = []ExamQuestion{}
	}
	_ = json.Unmarshal([]byte(bj), &b.GradeBands)
	return b, nil
}

func (s *Store) DeleteExamQuestionBank(userID int64, id string) error {
	res, err := s.db.Exec(`DELETE FROM exam_question_banks WHERE user_id=? AND id=?`, userID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ---------- 家长版反馈分享链接 ----------

func (s *Store) CreateExamShare(userID int64, paperID string, ttlHours int) (ExamShare, error) {
	if ttlHours <= 0 {
		ttlHours = 168
	}
	if ttlHours > 720 {
		ttlHours = 720
	}
	now := time.Now().Unix()
	sh := ExamShare{ID: NewID()[:20], UserID: userID, PaperID: paperID, ExpiresAt: now + int64(ttlHours)*3600, CreatedAt: now}
	tx, err := s.db.Begin()
	if err != nil {
		return sh, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE exam_shares SET revoked=1 WHERE user_id=? AND paper_id=? AND revoked=0`, userID, paperID); err != nil {
		return sh, err
	}
	if _, err := tx.Exec(`INSERT INTO exam_shares(id,user_id,paper_id,expires_at,revoked,created_at) VALUES(?,?,?,?,0,?)`, sh.ID, sh.UserID, sh.PaperID, sh.ExpiresAt, sh.CreatedAt); err != nil {
		return sh, err
	}
	return sh, tx.Commit()
}

func (s *Store) GetExamShare(id string) (ExamShare, error) {
	var sh ExamShare
	var revoked int
	err := s.db.QueryRow(`SELECT id,user_id,paper_id,expires_at,revoked,created_at FROM exam_shares WHERE id=?`, id).
		Scan(&sh.ID, &sh.UserID, &sh.PaperID, &sh.ExpiresAt, &revoked, &sh.CreatedAt)
	if err != nil {
		return sh, errors.New("分享链接不存在")
	}
	sh.Revoked = revoked != 0
	if sh.Revoked || sh.ExpiresAt < time.Now().Unix() {
		return sh, errors.New("分享链接已失效")
	}
	return sh, nil
}

func (s *Store) GetActiveExamShare(userID int64, paperID string) (*ExamShare, error) {
	var sh ExamShare
	var revoked int
	err := s.db.QueryRow(`SELECT id,user_id,paper_id,expires_at,revoked,created_at FROM exam_shares WHERE user_id=? AND paper_id=? AND revoked=0 AND expires_at>? ORDER BY created_at DESC LIMIT 1`, userID, paperID, time.Now().Unix()).
		Scan(&sh.ID, &sh.UserID, &sh.PaperID, &sh.ExpiresAt, &revoked, &sh.CreatedAt)
	if err != nil {
		return nil, err
	}
	sh.Revoked = revoked != 0
	return &sh, nil
}

func (s *Store) RevokeExamShares(userID int64, paperID string) error {
	_, err := s.db.Exec(`UPDATE exam_shares SET revoked=1 WHERE user_id=? AND paper_id=? AND revoked=0`, userID, paperID)
	return err
}

// ExamFileReferenced 判断某个用户文件是否还被任意试卷（含其他批次）引用，避免误删共用原件。
func (s *Store) ExamFileReferenced(userID int64, fileID string) (bool, error) {
	if strings.TrimSpace(fileID) == "" {
		return false, nil
	}
	var n int
	like := `%"file_id":"` + fileID + `"%`
	err := s.db.QueryRow(`SELECT COUNT(*) FROM exam_papers WHERE user_id=? AND (file_id=? OR pages LIKE ?)`, userID, fileID, like).Scan(&n)
	return n > 0, err
}

// ClaimExamReminder 原子占位一条考试提醒，避免同一批次同一事件重复通知。
func (s *Store) ClaimExamReminder(userID int64, batchID, kind, ref string, now int64) bool {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO exam_reminders(user_id,batch_id,kind,ref,sent_at) VALUES(?,?,?,?,?)`, userID, batchID, kind, ref, now)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}
