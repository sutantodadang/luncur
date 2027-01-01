package cli

import (
	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativepostgres"
)

func nativePostgresCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "native-postgres", Short: "Render an optional CloudNativePG database and backup/recovery manifests"}
	c := nativepostgres.DefaultConfig()
	create := &cobra.Command{
		Use: "render NAME", Short: "Print a new PostgreSQL Cluster (or new cluster recovery) without applying it", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c.Name = args[0]
			data, err := nativepostgres.Render(c)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	f := create.Flags()
	f.StringVarP(&c.Namespace, "namespace", "n", "", "Target workload namespace (required)")
	f.StringVar(&c.Image, "image", "", "CloudNativePG-compatible image with sha256 digest (required)")
	f.StringVar(&c.StorageClass, "storage-class", "", "Explicit CSI storage class (required)")
	f.StringVar(&c.Storage, "storage", c.Storage, "Storage per instance")
	f.IntVar(&c.Instances, "instances", c.Instances, "1 for lightweight or 3 for replication")
	f.BoolVar(&c.Synchronous, "synchronous", false, "Require one synchronous standby (three instances; may block writes)")
	f.StringVar(&c.Database, "database", c.Database, "Application database")
	f.StringVar(&c.Owner, "owner", c.Owner, "Non-superuser database owner")
	f.StringVar(&c.BackupStore, "backup-store", "", "Existing Barman ObjectStore for WAL and base backups")
	f.IntVar(&c.BackupHour, "backup-hour", c.BackupHour, "Daily backup hour in CNPG scheduler timezone")
	f.IntVar(&c.BackupMinute, "backup-minute", c.BackupMinute, "Daily backup minute")
	f.StringVar(&c.RestoreStore, "restore-store", "", "Existing recovery ObjectStore (creates a new cluster)")
	f.StringVar(&c.RestoreServer, "restore-server", "", "Source database server name in backup archive")
	f.StringVar(&c.RestoreTime, "restore-time", "", "Optional point-in-time recovery timestamp (RFC3339)")
	var ns string
	backup := &cobra.Command{
		Use: "backup BACKUP CLUSTER", Short: "Print a one-shot Barman plugin Backup request", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := nativepostgres.Backup(ns, args[0], args[1])
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	backup.Flags().StringVarP(&ns, "namespace", "n", "", "Database namespace (required)")
	cmd.AddCommand(create, backup)
	return cmd
}
