package app

var pluginDDL = []string{
	"CREATE TABLE IF NOT EXISTS `plugin_exports` (id bigint PRIMARY KEY AUTO_INCREMENT,plugin_id bigint NOT NULL,after_id bigint NOT NULL,request_id varchar(64) NOT NULL,status varchar(12) NOT NULL DEFAULT 'pending',attempt int NOT NULL DEFAULT 0,created_at timestamp DEFAULT CURRENT_TIMESTAMP,KEY idx_pending(status,id)) ENGINE=InnoDB",
	"CREATE TABLE IF NOT EXISTS `plugin_quotes` (log_id bigint PRIMARY KEY,plugin_id bigint NOT NULL,base_u bigint NOT NULL,final_u bigint NOT NULL,created_at timestamp DEFAULT CURRENT_TIMESTAMP) ENGINE=InnoDB",
	"CREATE TABLE IF NOT EXISTS `plugins` (" + `
 id bigint PRIMARY KEY AUTO_INCREMENT,name varchar(64) NOT NULL UNIQUE,endpoint varchar(240) NOT NULL,
 manifest text NOT NULL,approved text NOT NULL,secret_enc text NOT NULL,
 key_id bigint NOT NULL DEFAULT 1,enabled tinyint NOT NULL DEFAULT 0,
 last_alert bigint NOT NULL DEFAULT 0,
 updated_at timestamp DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	"CREATE TABLE IF NOT EXISTS `plugin_calls` (" + `
 id bigint PRIMARY KEY AUTO_INCREMENT,plugin_id bigint NOT NULL,call_id char(32) NOT NULL,
 request_id varchar(64) NOT NULL,capability varchar(32) NOT NULL,action varchar(32) NOT NULL,
 outcome varchar(20) NOT NULL,elapsed_ms bigint NOT NULL,created_at timestamp DEFAULT CURRENT_TIMESTAMP,
 KEY idx_plugin_time(plugin_id,created_at),KEY idx_time(created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func init() { schemaMigrationTables = append(schemaMigrationTables, pluginDDL...) }
