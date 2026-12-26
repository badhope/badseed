package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// RemoteConnection 是用户配置的一台远程主机的连接信息；密码/私钥只存密文，接口永不回传明文。
type RemoteConnection struct {
	ID               string `json:"id"`
	UserID           int64  `json:"-"`
	Name             string `json:"name"`
	Protocol         string `json:"protocol"` // ssh | local
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Username         string `json:"username"`
	AuthType         string `json:"auth_type"` // password | key
	SecretCipher     string `json:"-"`
	PassphraseCipher string `json:"-"`
	HasSecret        bool   `json:"has_secret"`
	HasPassphrase    bool   `json:"has_passphrase"`
	HostKey          string `json:"host_key_fingerprint"`
	HostKeyType      string `json:"host_key_type"`
	Runtime          string `json:"runtime"`                  // host | docker | wsl
	RuntimeTarget    string `json:"runtime_target"`           // 容器名或 WSL 发行版
	LocalEndpoint    string `json:"local_endpoint,omitempty"` // 本机 Docker Engine API 地址（unix:// 或 tcp://）
	DefaultRoot      string `json:"default_root"`
	LastTestAt       int64  `json:"last_test_at,omitempty"`
	LastOK           bool   `json:"last_ok"`
	LastError        string `json:"last_error,omitempty"`
	ProjectCount     int    `json:"project_count,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

func (s *Store) migrateRemote() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS remote_connections(
  id TEXT PRIMARY KEY, user_id INTEGER NOT NULL, name TEXT NOT NULL,
  protocol TEXT NOT NULL DEFAULT 'ssh', host TEXT NOT NULL, port INTEGER NOT NULL DEFAULT 22,
  username TEXT NOT NULL, auth_type TEXT NOT NULL DEFAULT 'password',
  secret_cipher TEXT NOT NULL DEFAULT '', passphrase_cipher TEXT NOT NULL DEFAULT '',
  host_key TEXT NOT NULL DEFAULT '', host_key_type TEXT NOT NULL DEFAULT '',
  runtime TEXT NOT NULL DEFAULT 'host', runtime_target TEXT NOT NULL DEFAULT '',
  local_endpoint TEXT NOT NULL DEFAULT '',
  default_root TEXT NOT NULL DEFAULT '',
  last_test_at INTEGER NOT NULL DEFAULT 0, last_ok INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS idx_remote_connections_user ON remote_connections(user_id, created_at DESC);
`)
	if err != nil {
		return err
	}
	for _, stmt := range []string{
		`ALTER TABLE remote_connections ADD COLUMN runtime TEXT NOT NULL DEFAULT 'host'`,
		`ALTER TABLE remote_connections ADD COLUMN runtime_target TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE remote_connections ADD COLUMN local_endpoint TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN remote_connection_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN remote_root TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE projects ADD COLUMN remote_sync_at INTEGER NOT NULL DEFAULT 0`,
	} {
		_, _ = s.db.Exec(stmt)
	}
	return nil
}

func scanRemoteConnection(sc interface{ Scan(...any) error }) (RemoteConnection, error) {
	var c RemoteConnection
	var lastOK int
	err := sc.Scan(&c.ID, &c.UserID, &c.Name, &c.Protocol, &c.Host, &c.Port, &c.Username, &c.AuthType,
		&c.SecretCipher, &c.PassphraseCipher, &c.HostKey, &c.HostKeyType, &c.Runtime, &c.RuntimeTarget, &c.LocalEndpoint, &c.DefaultRoot,
		&c.LastTestAt, &lastOK, &c.LastError, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return c, err
	}
	c.LastOK = lastOK != 0
	c.HasSecret = c.SecretCipher != ""
	c.HasPassphrase = c.PassphraseCipher != ""
	return c, nil
}

const remoteConnCols = `id, user_id, name, protocol, host, port, username, auth_type, secret_cipher, passphrase_cipher, host_key, host_key_type, runtime, runtime_target, local_endpoint, default_root, last_test_at, last_ok, last_error, created_at, updated_at`

func (s *Store) CreateRemoteConnection(c RemoteConnection) (RemoteConnection, error) {
	if c.ID == "" {
		c.ID = "rc-" + NewID()[:12]
	}
	if c.Protocol == "" {
		c.Protocol = "ssh"
	}
	if c.Port <= 0 {
		c.Port = 22
	}
	if c.AuthType == "" {
		c.AuthType = "password"
	}
	if c.Runtime == "" {
		c.Runtime = "host"
	}
	now := time.Now().Unix()
	c.CreatedAt, c.UpdatedAt = now, now
	_, err := s.db.Exec(`INSERT INTO remote_connections(id,user_id,name,protocol,host,port,username,auth_type,secret_cipher,passphrase_cipher,host_key,host_key_type,runtime,runtime_target,local_endpoint,default_root,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		c.ID, c.UserID, c.Name, c.Protocol, c.Host, c.Port, c.Username, c.AuthType, c.SecretCipher, c.PassphraseCipher, c.HostKey, c.HostKeyType, c.Runtime, c.RuntimeTarget, c.LocalEndpoint, c.DefaultRoot, c.CreatedAt, c.UpdatedAt)
	c.HasSecret = c.SecretCipher != ""
	c.HasPassphrase = c.PassphraseCipher != ""
	return c, err
}

func (s *Store) ListRemoteConnections(userID int64) ([]RemoteConnection, error) {
	rows, err := s.db.Query(`SELECT `+remoteConnCols+` FROM remote_connections WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteConnection{}
	for rows.Next() {
		c, err := scanRemoteConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE user_id=? AND remote_connection_id=?`, userID, out[i].ID).Scan(&out[i].ProjectCount)
	}
	return out, nil
}

func (s *Store) GetRemoteConnection(userID int64, id string) (RemoteConnection, error) {
	c, err := scanRemoteConnection(s.db.QueryRow(`SELECT `+remoteConnCols+` FROM remote_connections WHERE id=? AND user_id=?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return c, errors.New("远程连接不存在")
	}
	if err == nil {
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM projects WHERE user_id=? AND remote_connection_id=?`, userID, id).Scan(&c.ProjectCount)
	}
	return c, err
}

func (s *Store) UpdateRemoteConnection(c RemoteConnection) (RemoteConnection, error) {
	c.UpdatedAt = time.Now().Unix()
	res, err := s.db.Exec(`UPDATE remote_connections SET name=?, protocol=?, host=?, port=?, username=?, auth_type=?, secret_cipher=?, passphrase_cipher=?, host_key=?, host_key_type=?, runtime=?, runtime_target=?, local_endpoint=?, default_root=?, updated_at=? WHERE id=? AND user_id=?`,
		c.Name, c.Protocol, c.Host, c.Port, c.Username, c.AuthType, c.SecretCipher, c.PassphraseCipher, c.HostKey, c.HostKeyType, c.Runtime, c.RuntimeTarget, c.LocalEndpoint, c.DefaultRoot, c.UpdatedAt, c.ID, c.UserID)
	if err != nil {
		return c, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return c, errors.New("远程连接不存在")
	}
	return s.GetRemoteConnection(c.UserID, c.ID)
}

func (s *Store) SetRemoteConnectionTest(userID int64, id string, ok bool, errText string) error {
	v := 0
	if ok {
		v = 1
	}
	_, err := s.db.Exec(`UPDATE remote_connections SET last_test_at=?, last_ok=?, last_error=? WHERE id=? AND user_id=?`, time.Now().Unix(), v, strings.TrimSpace(errText), id, userID)
	return err
}

func (s *Store) DeleteRemoteConnection(userID int64, id string) error {
	res, err := s.db.Exec(`DELETE FROM remote_connections WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("远程连接不存在")
	}
	return nil
}

// SetProjectRemote 把项目绑定到一台远程连接与远程根目录；connID 为空表示解除绑定并保留本地镜像。
func (s *Store) SetProjectRemote(userID int64, projectID, connID, root string) error {
	if _, err := s.GetProject(userID, projectID); err != nil {
		return err
	}
	if connID != "" {
		if _, err := s.GetRemoteConnection(userID, connID); err != nil {
			return errors.New("远程连接不存在")
		}
	}
	root = strings.TrimSpace(root)
	if connID == "" {
		root = ""
	}
	_, err := s.db.Exec(`UPDATE projects SET remote_connection_id=?, remote_root=?, updated_at=? WHERE id=? AND user_id=?`, connID, root, time.Now().Unix(), projectID, userID)
	return err
}

func (s *Store) SetProjectRemoteSyncAt(userID int64, projectID string, ts int64) error {
	_, err := s.db.Exec(`UPDATE projects SET remote_sync_at=?, updated_at=? WHERE id=? AND user_id=?`, ts, time.Now().Unix(), projectID, userID)
	return err
}
