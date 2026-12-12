// Package store 管理 SQLite 连接、PRAGMA 与版本化迁移。
package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrExists 表示要创建的资源已存在。
var ErrExists = errors.New("already exists")

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Store 包装 *sql.DB，后续领域服务通过 DB() 执行查询。
type Store struct {
	db *sql.DB
}

// Open 打开数据库、应用 PRAGMA 并执行未应用的迁移。
func Open(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("创建数据库目录失败: %w", err)
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(0)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		db.Close()
		return nil, fmt.Errorf("设置数据库文件权限失败: %w", err)
	}
	store := &Store{db: db}
	if err := store.Migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

// DB 暴露底层连接，供领域服务使用。
func (s *Store) DB() *sql.DB {
	return s.db
}

// Ping 用于健康检查，不返回内部错误细节。
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, "SELECT 1").Scan(&one)
}

// Close 关闭数据库。
func (s *Store) Close() error {
	return s.db.Close()
}

// Migrate 按文件名顺序应用 migrations/*.sql，已应用版本跳过。
func (s *Store) Migrate(ctx context.Context) error {
	const createTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`
	if _, err := s.db.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("初始化迁移表失败: %w", err)
	}
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("读取迁移文件失败: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version, err := parseVersion(entry.Name())
		if err != nil {
			return err
		}
		applied, err := s.applied(ctx, version)
		if err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return fmt.Errorf("读取迁移 %s 失败: %w", entry.Name(), err)
		}
		if err := s.apply(ctx, version, string(body)); err != nil {
			return fmt.Errorf("应用迁移 %s 失败: %w", entry.Name(), err)
		}
	}
	return nil
}

// SchemaVersion 返回已应用的最大迁移版本，空库为 0。
func (s *Store) SchemaVersion(ctx context.Context) (int64, error) {
	var version int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version)
	return version, err
}

func (s *Store) applied(ctx context.Context, version int64) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&count); err != nil {
		return false, fmt.Errorf("查询迁移版本失败: %w", err)
	}
	return count > 0, nil
}

func (s *Store) apply(ctx context.Context, version int64, body string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, body); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`, version, time.Now().Unix()); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func parseVersion(name string) (int64, error) {
	prefix, _, ok := strings.Cut(name, "_")
	if !ok {
		return 0, fmt.Errorf("迁移文件名缺少版本号: %s", name)
	}
	version, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("迁移文件名版本号无效: %s", name)
	}
	if version <= 0 {
		return 0, fmt.Errorf("迁移版本号必须大于 0: %s", name)
	}
	return version, nil
}

// dsn 使用 URI 形式携带每个连接都必须生效的 PRAGMA。
func dsn(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	query := u.Query()
	query.Add("_pragma", "busy_timeout(15000)")
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "synchronous(NORMAL)")
	// 写事务一律 IMMEDIATE：先读后写的事务在并发下升级快照会失败，
	// busy_timeout 无法覆盖这种升级（SQLITE_BUSY_SNAPSHOT）。
	query.Add("_txlock", "immediate")
	u.RawQuery = query.Encode()
	return u.String()
}
