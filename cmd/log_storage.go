package cmd

import (
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/op"
	"github.com/glebarez/sqlite"
	"github.com/spf13/cobra"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func init() {
	var pause time.Duration
	storage := &cobra.Command{
		Use:          "log-storage [migrate|verify|restore] <sqlite-file>",
		Short:        "Verify SQLite log bodies, migrate to shared blocks or restore legacy storage",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			mode := args[0]
			if mode != "migrate" && mode != "verify" && mode != "restore" {
				return fmt.Errorf("unknown storage mode %q", mode)
			}
			path, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			file := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
			file.RawQuery = "mode=rw&_txlock=immediate&_pragma=busy_timeout(10000)"
			if mode == "verify" {
				file.RawQuery = "mode=ro&_pragma=busy_timeout(10000)"
			}
			// Only open an existing file, without starting tasks or migrating unrelated tables.
			conn, err := gorm.Open(sqlite.Open(file.String()), &gorm.Config{Logger: logger.Discard})
			if err != nil {
				return err
			}
			pool, err := conn.DB()
			if err != nil {
				return err
			}
			defer pool.Close()
			pool.SetMaxOpenConns(1)
			conn = conn.WithContext(cmd.Context())
			if !conn.Migrator().HasTable("relay_logs") {
				return fmt.Errorf("missing relay_logs")
			}
			if mode == "migrate" {
				if err := db.EnsureLogBlocks(conn); err != nil {
					return err
				}
			}
			var last int64
			var checked, changed int
			for {
				var ids []int64
				if err := conn.Table("relay_logs").Where("id > ?", last).Order("id").Limit(256).Pluck("id", &ids).Error; err != nil {
					return err
				}
				if len(ids) == 0 {
					break
				}
				for _, id := range ids {
					done, err := op.RewriteLogBody(conn, id, mode)
					if err != nil {
						return fmt.Errorf("relay log %d: %w", id, err)
					}
					checked++
					if done {
						changed++
						time.Sleep(pause)
					}
					last = id
				}
				cmd.Printf("%s checked=%d changed=%d\n", mode, checked, changed)
			}
			return nil
		},
	}
	storage.Flags().DurationVar(&pause, "pause", 0, "delay between rewritten logs")
	rootCmd.AddCommand(storage)
}
