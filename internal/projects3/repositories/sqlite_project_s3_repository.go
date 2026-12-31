package repositories

import (
	"context"
	"database/sql"
	"errors"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

func (r *SQLiteRepository) Save(ctx context.Context, c ProjectS3) error {
	_, err := r.db.ExecContext(ctx, `
INSERT INTO project_s3 (project_id, endpoint, region, bucket, access_key_enc, secret_key_enc)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(project_id) DO UPDATE SET
  endpoint = excluded.endpoint, region = excluded.region, bucket = excluded.bucket,
  access_key_enc = excluded.access_key_enc, secret_key_enc = excluded.secret_key_enc`,
		c.ProjectID, c.Endpoint, c.Region, c.Bucket, c.AccessKeyEnc, c.SecretKeyEnc)
	return err
}

func (r *SQLiteRepository) Get(ctx context.Context, projectID int64) (ProjectS3, error) {
	var c ProjectS3
	err := r.db.QueryRowContext(ctx,
		`SELECT project_id, endpoint, region, bucket, access_key_enc, secret_key_enc
		 FROM project_s3 WHERE project_id = ?`, projectID,
	).Scan(&c.ProjectID, &c.Endpoint, &c.Region, &c.Bucket, &c.AccessKeyEnc, &c.SecretKeyEnc)
	if errors.Is(err, sql.ErrNoRows) {
		return ProjectS3{}, ErrNotFound
	}
	return c, err
}

func (r *SQLiteRepository) Delete(ctx context.Context, projectID int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM project_s3 WHERE project_id = ?`, projectID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
