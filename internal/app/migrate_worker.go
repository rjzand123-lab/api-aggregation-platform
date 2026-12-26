package app

var workerTables = []string{
	`CREATE TABLE IF NOT EXISTS ` + "`worker_jobs`" + ` (
 code varchar(64) PRIMARY KEY, name varchar(96) NOT NULL, group_name varchar(32) NOT NULL,
 schedule varchar(64) NOT NULL, timezone varchar(64) NOT NULL,
 timeout_sec int NOT NULL,max_attempts int NOT NULL,backoff_sec int NOT NULL,max_backoff_sec int NOT NULL,
 concurrency int NOT NULL,dedupe_mode varchar(16) NOT NULL,overlap_policy varchar(16) NOT NULL,
 enabled tinyint NOT NULL DEFAULT 1,next_run_at datetime,last_run_at datetime,
 updated_at timestamp DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
 KEY idx_due(enabled,next_run_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS ` + "`worker_runs`" + ` (
 id bigint PRIMARY KEY AUTO_INCREMENT,job_code varchar(64) NOT NULL,dedupe_key varchar(191) NOT NULL,
 trigger_type varchar(16) NOT NULL,retry_of bigint,request_id varchar(64) NOT NULL DEFAULT '',
 admin_id int NOT NULL DEFAULT 0,status varchar(16) NOT NULL DEFAULT 'pending',
 attempt int NOT NULL DEFAULT 0,max_attempts int NOT NULL,
 scheduled_at datetime NOT NULL, started_at datetime, finished_at datetime,
 lease_owner varchar(64), lease_until datetime,reclaim_count int NOT NULL DEFAULT 0,
 duration_ms bigint NOT NULL DEFAULT 0,error_code varchar(32) DEFAULT '',error_summary varchar(512) DEFAULT '',
 result_json json,alert_pending tinyint NOT NULL DEFAULT 0,created_at timestamp DEFAULT CURRENT_TIMESTAMP,
 UNIQUE KEY uq_slot(job_code,dedupe_key), KEY idx_due(status,scheduled_at),
 KEY idx_job(job_code,status),KEY idx_lease(status,lease_until),KEY idx_events(alert_pending,id),
 KEY idx_admin(admin_id,created_at),KEY idx_created(created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS ` + "`worker_attempts`" + ` (
 run_id bigint NOT NULL, attempt int NOT NULL,started_at datetime NOT NULL,finished_at datetime NOT NULL,
 duration_ms bigint NOT NULL,error_code varchar(32) NOT NULL,error_summary varchar(512) NOT NULL,
 PRIMARY KEY(run_id,attempt)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func init() {
	schemaMigrationTables = append(schemaMigrationTables, workerTables...)
}
