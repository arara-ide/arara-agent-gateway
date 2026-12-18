package store

import (
	"context"
	"database/sql"
	"errors"
)

type InstanceLease struct {
	Generation int64
	DeadlineMS int64
}

func (s *Store) InstanceLease(ctx context.Context, id string) (InstanceLease, error) {
	var lease InstanceLease
	err := s.db.QueryRowContext(ctx, "SELECT generation, deadline_ms FROM instance_leases WHERE instance_id = ?", id).
		Scan(&lease.Generation, &lease.DeadlineMS)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return lease, err
}

func (s *Store) SetInstanceLease(ctx context.Context, id string, lease InstanceLease) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO instance_leases (instance_id,generation,deadline_ms) VALUES (?,?,?)
		ON CONFLICT(instance_id) DO UPDATE SET generation=excluded.generation, deadline_ms=excluded.deadline_ms`,
		id, lease.Generation, lease.DeadlineMS)
	return err
}

func (s *Store) ExpiredInstances(ctx context.Context, nowMS int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.id FROM instances i JOIN instance_leases l ON l.instance_id=i.id
		WHERE i.state != ? AND l.deadline_ms <= ?`, StateStopped, nowMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
