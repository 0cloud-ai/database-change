CREATE TABLE dbchange_scenario_failed_upgrade (id integer PRIMARY KEY, code integer NOT NULL);
CREATE UNIQUE INDEX ix_scenario_codes ON dbchange_scenario_failed_upgrade(code);
