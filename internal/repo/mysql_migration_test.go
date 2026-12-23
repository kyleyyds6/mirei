package repo

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// MIREI_TEST_MIGRATION_DSN 仅用于本机迁移测试，需要建库和删库权限。
// MySQL DDL 会隐式提交，两条路径分别使用本次创建的随机空库。
func TestVideoTranscriptionMigration(t *testing.T) {
	dsn := os.Getenv("MIREI_TEST_MIGRATION_DSN")
	if dsn == "" {
		t.Skip("set MIREI_TEST_MIGRATION_DSN to test migrations on local MySQL")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || cfg.Net != "tcp" || (cfg.Addr != "127.0.0.1:3306" && cfg.Addr != "localhost:3306") {
		t.Fatal("expected local MySQL DSN on port 3306")
	}
	cfg.DBName = ""
	admin, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	for _, path := range []string{"fresh", "upgrade"} {
		t.Run("002/"+path, func(t *testing.T) {
			name := "mirei_migration_" + strings.ToLower(rand.Text())
			if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
					t.Errorf("clean up %s: %v", name, err)
				}
			})
			local := cfg.Clone()
			local.DBName = name
			local.MultiStatements = true
			db, err := sql.Open("mysql", local.FormatDSN())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			apply := func(file string) {
				t.Helper()
				script, err := os.ReadFile(filepath.Join("..", "..", "migrations", file))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(string(script)); err != nil {
					t.Fatalf("%s: %v", file, err)
				}
			}
			apply("001_create_videos.sql")
			if path == "upgrade" {
				if _, err := db.Exec(`INSERT INTO videos (source_url, status) VALUES
					('https://example.org/old', 'ready'), ('https://example.org/pending', 'queued')`); err != nil {
					t.Fatal(err)
				}
			}
			apply("002_video_transcriptions.sql")

			var indexed bool
			if err := db.QueryRow(`SELECT EXISTS (
				SELECT 1 FROM information_schema.statistics
				WHERE table_schema = DATABASE() AND table_name = 'videos'
				GROUP BY index_name
				HAVING GROUP_CONCAT(column_name ORDER BY seq_in_index) = 'transcription_requested,status,id'
			)`).Scan(&indexed); err != nil {
				t.Fatal(err)
			}
			if !indexed {
				t.Fatal("missing videos index on (transcription_requested, status, id)")
			}

			// 旧版应用在迁移后仍然省略新列。
			if _, err := db.Exec("INSERT INTO videos (source_url) VALUES ('https://example.org/legacy')"); err != nil {
				t.Fatal(err)
			}
			var unmarked, total int
			if err := db.QueryRow(`SELECT COUNT(*), SUM(transcription_requested = 0)
				FROM videos`).Scan(&total, &unmarked); err != nil {
				t.Fatal(err)
			}
			want := 1
			if path == "upgrade" {
				want = 3
			}
			if total != want || unmarked != want {
				t.Fatalf("videos=%d unmarked=%d, want %d/%d", total, unmarked, want, want)
			}
			var tasks int
			if err := db.QueryRow("SELECT COUNT(*) FROM transcriptions").Scan(&tasks); err != nil {
				t.Fatal(err)
			}
			if tasks != 0 {
				t.Fatalf("expected no tasks after migration, got %d", tasks)
			}
			var columns, primaryKey string
			if err := db.QueryRow(`SELECT GROUP_CONCAT(column_name ORDER BY column_name),
				COALESCE(GROUP_CONCAT(IF(column_key = 'PRI', column_name, NULL)), '')
				FROM information_schema.columns
				WHERE table_schema = DATABASE() AND table_name = 'transcriptions'`).Scan(&columns, &primaryKey); err != nil {
				t.Fatal(err)
			}
			if columns != "attempt,created_at,phase,updated_at,video_id" || primaryKey != "video_id" {
				t.Fatalf("unexpected 002 transcriptions columns=%q primary key=%q", columns, primaryKey)
			}

			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			res, err := tx.Exec(`INSERT INTO videos (source_url, status, transcription_requested)
				VALUES ('https://example.org/new', 'ready', 1)`)
			if err != nil {
				t.Fatal(err)
			}
			id, err := res.LastInsertId()
			if err != nil {
				t.Fatal(err)
			}
			const enqueue = "INSERT INTO transcriptions (video_id) VALUES (?)"
			if _, err := tx.Exec(enqueue, id); err != nil {
				t.Fatal(err)
			}
			var phase string
			var attempt int
			var timestamps bool
			if err := tx.QueryRow(`SELECT phase, attempt, created_at > 0 AND updated_at >= created_at
				FROM transcriptions WHERE video_id = ?`, id).Scan(&phase, &attempt, &timestamps); err != nil {
				t.Fatal(err)
			}
			if phase != "queued" || attempt != 1 || !timestamps {
				t.Fatalf("phase=%q attempt=%d valid timestamps=%t", phase, attempt, timestamps)
			}
			var duplicate *mysql.MySQLError
			if _, err := tx.Exec(enqueue, id); !errors.As(err, &duplicate) || duplicate.Number != 1062 {
				t.Fatalf("expected duplicate video_id error 1062, got %v", err)
			}
			var orphan *mysql.MySQLError
			if _, err := tx.Exec(enqueue, id+1); !errors.As(err, &orphan) || orphan.Number != 1452 {
				t.Fatalf("expected missing video foreign key error 1452, got %v", err)
			}
		})
	}
}
