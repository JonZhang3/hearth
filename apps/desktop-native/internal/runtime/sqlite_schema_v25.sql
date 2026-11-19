-- Generated from packages/runtime/src/storage.ts and its navigation/sidebar constructors.

-- Frozen at schema version 25. Later schema changes belong in Native migrations.

-- Fresh databases only. Existing databases require their actual data migrations.

CREATE TABLE schema_migrations (
          version INTEGER PRIMARY KEY,
          applied_at TEXT NOT NULL
        );

CREATE TABLE provider_instances (
            instance_id TEXT PRIMARY KEY,
            kind TEXT NOT NULL,
            display_name TEXT NOT NULL,
            enabled INTEGER NOT NULL,
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE workspace_sessions (
            workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE application_session (
            singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
            schema_version INTEGER NOT NULL,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE ssh_targets (
            id TEXT PRIMARY KEY,
            source TEXT NOT NULL CHECK (source IN ('ssh-config', 'manual')),
            config_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE terminal_agent_recovery (
            workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
            tab_id TEXT NOT NULL,
            pane_id TEXT NOT NULL,
            agent_kind TEXT NOT NULL CHECK (agent_kind IN ('codex', 'claude', 'pi', 'opencode')),
            provider_session_id TEXT NOT NULL,
            session_file TEXT,
            cwd TEXT NOT NULL,
            config_json TEXT NOT NULL,
            status TEXT NOT NULL CHECK (status IN ('live', 'quit', 'claimed', 'failed')),
            captured_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            metadata_json TEXT,
            PRIMARY KEY(workspace_id, tab_id, pane_id)
          );

CREATE TABLE provider_application_settings (
            singleton_id INTEGER PRIMARY KEY CHECK (singleton_id = 1),
            settings_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE provider_model_catalogs (
            instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            kind TEXT NOT NULL,
            config_fingerprint TEXT NOT NULL,
            models_json TEXT NOT NULL,
            discovered_at TEXT NOT NULL
          );

CREATE TABLE provider_snapshot_cache (
            instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            kind TEXT NOT NULL,
            config_fingerprint TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            checked_at TEXT NOT NULL
          );

CREATE TABLE chat_threads (
            thread_id TEXT PRIMARY KEY,
            workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE chat_messages (
            message_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE INDEX chat_messages_thread_created
            ON chat_messages(thread_id, created_at, message_id);

CREATE TABLE chat_activities (
            activity_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE INDEX chat_activities_thread_created
            ON chat_activities(thread_id, created_at, activity_id);

CREATE TABLE chat_events (
            sequence INTEGER PRIMARY KEY AUTOINCREMENT,
            event_id TEXT NOT NULL UNIQUE,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            event_type TEXT NOT NULL,
            payload_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            command_id TEXT
          );

CREATE INDEX chat_events_command ON chat_events(command_id);

CREATE TABLE provider_sessions (
            thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE TABLE provider_turns (
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            turn_id TEXT NOT NULL,
            status TEXT NOT NULL,
            native_refs_json TEXT,
            created_at TEXT NOT NULL,
            PRIMARY KEY(thread_id, turn_id)
          );

CREATE TABLE chat_command_receipts (
            command_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            result_sequence INTEGER NOT NULL,
            accepted_at TEXT NOT NULL
          );

CREATE INDEX chat_threads_parent
            ON chat_threads(json_extract(snapshot_json, '$.parentThreadId'));

CREATE TABLE chat_agent_commands (
            command_id TEXT PRIMARY KEY,
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            prompt TEXT NOT NULL,
            status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'done', 'failed', 'canceled')),
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          , root_thread_id TEXT, root_turn_id TEXT, owner_turn_id TEXT, kind TEXT NOT NULL DEFAULT 'task'
            CHECK (kind IN ('task', 'notification')));

CREATE INDEX chat_agent_commands_thread_status
            ON chat_agent_commands(thread_id, status, created_at, command_id);

CREATE TABLE chat_agent_notifications (
            notification_key TEXT PRIMARY KEY,
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            child_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            created_at TEXT NOT NULL
          );

CREATE TABLE chat_provider_agents (
            parent_thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            agent_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id)
          );

CREATE INDEX chat_provider_agents_parent_updated
            ON chat_provider_agents(parent_thread_id, updated_at, agent_id);

CREATE TABLE chat_provider_agent_messages (
            parent_thread_id TEXT NOT NULL,
            agent_id TEXT NOT NULL,
            message_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id, message_id),
            FOREIGN KEY(parent_thread_id, agent_id)
              REFERENCES chat_provider_agents(parent_thread_id, agent_id) ON DELETE CASCADE
          );

CREATE INDEX chat_provider_agent_messages_order
            ON chat_provider_agent_messages(parent_thread_id, agent_id, created_at, message_id);

CREATE TABLE chat_provider_agent_activities (
            parent_thread_id TEXT NOT NULL,
            agent_id TEXT NOT NULL,
            activity_id TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL,
            PRIMARY KEY(parent_thread_id, agent_id, activity_id),
            FOREIGN KEY(parent_thread_id, agent_id)
              REFERENCES chat_provider_agents(parent_thread_id, agent_id) ON DELETE CASCADE
          );

CREATE INDEX chat_provider_agent_activities_order
            ON chat_provider_agent_activities(parent_thread_id, agent_id, created_at, activity_id);

CREATE INDEX chat_agent_commands_owner_turn
            ON chat_agent_commands(parent_thread_id, owner_turn_id, status, created_at, command_id);

CREATE INDEX chat_agent_commands_root_turn
            ON chat_agent_commands(root_thread_id, root_turn_id, status, created_at, command_id);

CREATE TABLE provider_accounts (
            account_id TEXT PRIMARY KEY,
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            provider_kind TEXT NOT NULL CHECK (provider_kind IN ('codex', 'claude')),
            snapshot_json TEXT NOT NULL,
            auth_path TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          );

CREATE INDEX provider_accounts_instance_updated
            ON provider_accounts(provider_instance_id, updated_at DESC, account_id);

CREATE TABLE provider_account_selections (
            provider_instance_id TEXT PRIMARY KEY REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            account_id TEXT,
            updated_at TEXT NOT NULL
          );

CREATE TABLE "provider_history_imports" (
            provider_instance_id TEXT NOT NULL,
            provider_account_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            thread_id TEXT NOT NULL UNIQUE REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            synchronized_at TEXT NOT NULL,
            activated_at TEXT,
            native_updated_at TEXT,
            last_sync_error TEXT,
            PRIMARY KEY(provider_instance_id, provider_account_id, native_session_id)
          );

CREATE TABLE "provider_history_items" (
            provider_instance_id TEXT NOT NULL,
            provider_account_id TEXT NOT NULL,
            native_session_id TEXT NOT NULL,
            native_item_key TEXT NOT NULL,
            projection_kind TEXT NOT NULL,
            projection_id TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, provider_account_id, native_session_id, native_item_key),
            FOREIGN KEY(provider_instance_id, provider_account_id, native_session_id)
              REFERENCES "provider_history_imports"(provider_instance_id, provider_account_id, native_session_id)
              ON DELETE CASCADE
          );

CREATE TABLE project_scripts (
            id TEXT PRIMARY KEY,
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            name TEXT NOT NULL,
            command TEXT NOT NULL,
            created_at TEXT NOT NULL,
            updated_at TEXT NOT NULL
          , working_directory TEXT NOT NULL DEFAULT '.');

CREATE INDEX project_scripts_project_created
            ON project_scripts(project_id, created_at);

CREATE TABLE provider_codex_reset_attempts (
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            provider_account_id TEXT NOT NULL,
            request_id TEXT NOT NULL,
            offer_revision TEXT NOT NULL,
            created_at TEXT NOT NULL,
            PRIMARY KEY(provider_instance_id, provider_account_id)
          );

CREATE TABLE chat_composer_submissions (
            command_id TEXT PRIMARY KEY,
            thread_id TEXT NOT NULL REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            message_id TEXT NOT NULL UNIQUE,
            fingerprint TEXT NOT NULL,
            snapshot_json TEXT NOT NULL,
            original_json TEXT
          );

CREATE INDEX chat_composer_submissions_thread ON chat_composer_submissions(thread_id);

CREATE TABLE remote_event_cursors(host_id TEXT PRIMARY KEY REFERENCES ssh_targets(id) ON DELETE CASCADE, incarnation TEXT NOT NULL, sequence INTEGER NOT NULL);

CREATE TABLE project_host_bindings (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
      host_key TEXT NOT NULL,
      ssh_target_id TEXT REFERENCES ssh_targets(id) ON DELETE RESTRICT,
      root_path TEXT NOT NULL,
      snapshot_json TEXT NOT NULL,
      UNIQUE(project_id, host_key),
      UNIQUE(host_key, root_path)
    );

CREATE TABLE "workspaces" (
      id TEXT PRIMARY KEY,
      project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
      binding_id TEXT NOT NULL REFERENCES project_host_bindings(id),
      path TEXT NOT NULL,
      branch TEXT,
      head TEXT,
      is_main_worktree INTEGER NOT NULL,
      availability TEXT NOT NULL CHECK (availability IN ('available', 'unavailable')),
      display_name TEXT,
      UNIQUE(binding_id, path)
    );

CREATE INDEX workspaces_project_binding ON workspaces(project_id, binding_id);

CREATE TABLE "projects" (
            id TEXT PRIMARY KEY, name TEXT NOT NULL, root_path TEXT NOT NULL,
            vcs TEXT NOT NULL CHECK (vcs IN ('git', 'none')),
            created_at TEXT NOT NULL, updated_at TEXT NOT NULL, work_root_name TEXT,
            icon_preference_json TEXT NOT NULL DEFAULT '{"kind":"automatic"}', automatic_icon_json TEXT
          );

CREATE TABLE detached_remote_workspaces (
            binding_id TEXT NOT NULL REFERENCES project_host_bindings(id) ON DELETE CASCADE,
            path TEXT NOT NULL, PRIMARY KEY(binding_id, path)
          );

CREATE INDEX chat_threads_branch_root ON chat_threads(json_extract(snapshot_json, '$.branch.rootThreadId'));

CREATE TABLE mcp_associations (
            provider_instance_id TEXT NOT NULL REFERENCES provider_instances(instance_id) ON DELETE CASCADE,
            target TEXT NOT NULL, name TEXT NOT NULL, group_id TEXT NOT NULL, fingerprint TEXT,
            PRIMARY KEY(provider_instance_id, target, name)
          );

CREATE TABLE mcp_edit_operations (id TEXT PRIMARY KEY, state_json TEXT NOT NULL);

CREATE TABLE managed_mcp (id TEXT PRIMARY KEY, encrypted TEXT NOT NULL);

CREATE TABLE simulator_thread_state (
            thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
            snapshot_json TEXT NOT NULL
          );

CREATE TABLE simulator_device_generations (
            device_id TEXT PRIMARY KEY,
            generation INTEGER NOT NULL
          );

CREATE TABLE sidebar_project_order (id TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE, position INTEGER NOT NULL);

CREATE TABLE sidebar_workspace_order (id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, position INTEGER NOT NULL);

CREATE TRIGGER sidebar_project_added AFTER INSERT ON projects BEGIN
            INSERT INTO sidebar_project_order(id, position) VALUES (NEW.id, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_project_order));
          END;

CREATE TRIGGER sidebar_workspace_added AFTER INSERT ON workspaces BEGIN
            INSERT INTO sidebar_workspace_order(id, position) VALUES (NEW.id, (SELECT COALESCE(MAX(position), 0) + 1 FROM sidebar_workspace_order));
          END;

CREATE TABLE sidebar_pins (
            kind TEXT NOT NULL, target_id TEXT NOT NULL, position INTEGER NOT NULL,
            project_id TEXT REFERENCES projects(id) ON DELETE CASCADE,
            workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
            PRIMARY KEY(kind, target_id),
            CHECK ((kind = 'project' AND project_id = target_id AND workspace_id IS NULL)
              OR (kind = 'workspace' AND workspace_id = target_id AND project_id IS NULL))
          );

CREATE TABLE integration_state (id TEXT PRIMARY KEY, value_json TEXT NOT NULL);

CREATE TABLE removed_local_workspaces (
            project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
            path TEXT NOT NULL, PRIMARY KEY(project_id, path)
          );

CREATE INDEX chat_child_messages_ordinal ON chat_provider_agent_messages(parent_thread_id, agent_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), message_id);

CREATE INDEX chat_child_activities_ordinal ON chat_provider_agent_activities(parent_thread_id, agent_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), activity_id);

CREATE INDEX chat_events_thread_sequence ON chat_events(thread_id, sequence);

CREATE INDEX chat_messages_thread_ordinal ON chat_messages(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, message_id);

CREATE INDEX chat_activities_thread_ordinal ON chat_activities(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER), created_at, activity_id);

CREATE INDEX chat_agent_execution_turn ON chat_activities(
        thread_id, json_extract(snapshot_json, '$.logicalTurnId'), CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER))
        WHERE json_extract(snapshot_json, '$.eventType') = 'chat.agent.execution';

CREATE INDEX chat_messages_user_ordinal ON chat_messages(
        thread_id, CAST(json_extract(snapshot_json, '$.ordinal') AS INTEGER))
        WHERE json_extract(snapshot_json, '$.role') = 'user'
          AND COALESCE(json_extract(snapshot_json, '$.source'), 'user') <> 'agent-notification';

CREATE TABLE chat_navigation_schema (version INTEGER PRIMARY KEY);

CREATE TABLE chat_navigation (
        thread_id TEXT PRIMARY KEY REFERENCES chat_threads(thread_id) ON DELETE CASCADE,
        workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
        archived INTEGER NOT NULL, has_messages INTEGER NOT NULL,
        working INTEGER NOT NULL, attention INTEGER NOT NULL DEFAULT 0, starting INTEGER NOT NULL DEFAULT 0,
        sort_at TEXT NOT NULL, response_at TEXT
      );

CREATE INDEX chat_navigation_order ON chat_navigation(workspace_id, archived, sort_at DESC, thread_id DESC);

CREATE INDEX chat_navigation_user_message ON chat_messages(thread_id, created_at DESC) WHERE json_extract(snapshot_json, '$.role') = 'user';

CREATE INDEX chat_navigation_working ON chat_navigation(working) WHERE working = 1;

CREATE INDEX chat_navigation_attention ON chat_navigation(attention) WHERE attention = 1;

CREATE INDEX chat_navigation_starting ON chat_navigation(starting) WHERE starting = 1;

CREATE INDEX chat_navigation_assistant ON chat_messages(thread_id, created_at DESC, message_id DESC) WHERE json_extract(snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0;

CREATE INDEX chat_navigation_pending ON chat_activities(thread_id, json_extract(snapshot_json, '$.kind'), json_extract(snapshot_json, '$.turnId')) WHERE json_extract(snapshot_json, '$.status') IN ('pending', 'running');

CREATE INDEX chat_navigation_activity ON chat_activities(thread_id, json_extract(snapshot_json, '$.kind'), json_extract(snapshot_json, '$.turnId'));

CREATE TABLE chat_navigation_versions (workspace_id TEXT PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE, version INTEGER NOT NULL);

CREATE TRIGGER chat_navigation_insert AFTER INSERT ON chat_threads BEGIN
        INSERT INTO chat_navigation(thread_id, workspace_id, archived, has_messages, working, sort_at)
        VALUES (NEW.thread_id, NEW.workspace_id, json_extract(NEW.snapshot_json, '$.archivedAt') IS NOT NULL,
          json_extract(NEW.snapshot_json, '$.messageCount') > 0, json_extract(NEW.snapshot_json, '$.status') = 'running', COALESCE(json_extract(NEW.snapshot_json, '$.updatedAt'), json_extract(NEW.snapshot_json, '$.createdAt')));
      END;

CREATE TRIGGER chat_navigation_update AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.branch.active') IS NOT json_extract(NEW.snapshot_json, '$.branch.active')
        OR OLD.workspace_id IS NOT NEW.workspace_id
        OR json_extract(OLD.snapshot_json, '$.archivedAt') IS NOT json_extract(NEW.snapshot_json, '$.archivedAt')
        OR json_extract(OLD.snapshot_json, '$.messageCount') IS NOT json_extract(NEW.snapshot_json, '$.messageCount')
        OR json_extract(OLD.snapshot_json, '$.status') IS NOT json_extract(NEW.snapshot_json, '$.status')
        OR json_extract(OLD.snapshot_json, '$.latestTurn.state') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.state')
        OR json_extract(OLD.snapshot_json, '$.latestTurn.turnId') IS NOT json_extract(NEW.snapshot_json, '$.latestTurn.turnId')
        OR json_extract(OLD.snapshot_json, '$.activeTurnId') IS NOT json_extract(NEW.snapshot_json, '$.activeTurnId')
        OR json_extract(OLD.snapshot_json, '$.interactionMode') IS NOT json_extract(NEW.snapshot_json, '$.interactionMode')
      BEGIN
        UPDATE chat_navigation SET workspace_id = NEW.workspace_id,
          archived = json_extract(NEW.snapshot_json, '$.archivedAt') IS NOT NULL,
          has_messages = json_extract(NEW.snapshot_json, '$.messageCount') > 0,
          working = json_extract(NEW.snapshot_json, '$.status') = 'running' WHERE thread_id = NEW.thread_id;
        UPDATE chat_navigation SET response_at = (SELECT COALESCE(json_extract(snapshot_json, '$.lastContentAt'), created_at)
          FROM chat_messages WHERE thread_id = NEW.thread_id AND json_extract(snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(snapshot_json, '$.content'), ''))) > 0 ORDER BY created_at DESC, message_id DESC LIMIT 1) WHERE thread_id = NEW.thread_id;
        UPDATE chat_navigation SET attention = EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
  WHERE a.thread_id = chat_navigation.thread_id AND (
    (json_extract(a.snapshot_json, '$.status') IN ('pending', 'running') AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
      AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
    OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
      AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
      AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId')))),
          sort_at = COALESCE((SELECT MAX(created_at) FROM chat_messages WHERE thread_id = chat_navigation.thread_id AND json_extract(snapshot_json, '$.role') = 'user'), (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = chat_navigation.thread_id)) WHERE thread_id = NEW.thread_id;
      END;

CREATE TRIGGER chat_navigation_empty_sort_update AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.messageCount') = 0
        AND json_extract(NEW.snapshot_json, '$.messageCount') = 0
        AND json_extract(OLD.snapshot_json, '$.draftRevision') IS json_extract(NEW.snapshot_json, '$.draftRevision')
        AND json_extract(OLD.snapshot_json, '$.updatedAt') IS NOT json_extract(NEW.snapshot_json, '$.updatedAt')
      BEGIN
        UPDATE chat_navigation SET sort_at = COALESCE(json_extract(NEW.snapshot_json, '$.updatedAt'), json_extract(NEW.snapshot_json, '$.createdAt'))
          WHERE thread_id = NEW.thread_id AND has_messages = 0;
      END;

CREATE TRIGGER chat_navigation_version_insert AFTER INSERT ON chat_navigation BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;

CREATE TRIGGER chat_branch_navigation_version AFTER UPDATE ON chat_threads
      WHEN json_extract(OLD.snapshot_json, '$.branch.active') IS NOT json_extract(NEW.snapshot_json, '$.branch.active') BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;

CREATE TRIGGER chat_navigation_version_update AFTER UPDATE ON chat_navigation
      WHEN OLD.workspace_id IS NOT NEW.workspace_id OR OLD.archived != NEW.archived OR OLD.has_messages != NEW.has_messages OR OLD.sort_at != NEW.sort_at
      BEGIN
        INSERT INTO chat_navigation_versions VALUES (NEW.workspace_id, 1) ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
        INSERT INTO chat_navigation_versions(workspace_id, version)
          SELECT OLD.workspace_id, 1 WHERE OLD.workspace_id IS NOT NEW.workspace_id
          ON CONFLICT(workspace_id) DO UPDATE SET version = version + 1;
      END;

CREATE TRIGGER chat_navigation_version_delete AFTER DELETE ON chat_navigation BEGIN
        UPDATE chat_navigation_versions SET version = version + 1 WHERE workspace_id = OLD.workspace_id;
      END;

CREATE TRIGGER chat_navigation_activity_INSERT AFTER INSERT ON chat_activities
        WHEN json_extract(NEW.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
          UPDATE chat_navigation SET attention = EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
  WHERE a.thread_id = chat_navigation.thread_id AND (
    (json_extract(a.snapshot_json, '$.status') IN ('pending', 'running') AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
      AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
    OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
      AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
      AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId')))) WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_session_INSERT AFTER INSERT ON provider_sessions BEGIN
          UPDATE chat_navigation SET starting = EXISTS(SELECT 1 FROM provider_sessions s WHERE s.thread_id = chat_navigation.thread_id AND json_extract(s.snapshot_json, '$.status') = 'starting') WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_activity_UPDATE AFTER UPDATE ON chat_activities
        WHEN json_extract(NEW.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
          UPDATE chat_navigation SET attention = EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
  WHERE a.thread_id = chat_navigation.thread_id AND (
    (json_extract(a.snapshot_json, '$.status') IN ('pending', 'running') AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
      AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
    OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
      AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
      AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId')))) WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_session_UPDATE AFTER UPDATE ON provider_sessions BEGIN
          UPDATE chat_navigation SET starting = EXISTS(SELECT 1 FROM provider_sessions s WHERE s.thread_id = chat_navigation.thread_id AND json_extract(s.snapshot_json, '$.status') = 'starting') WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_activity_DELETE AFTER DELETE ON chat_activities
        WHEN json_extract(OLD.snapshot_json, '$.kind') IN ('approval', 'user-input', 'plan') BEGIN
          UPDATE chat_navigation SET attention = EXISTS(SELECT 1 FROM chat_activities a JOIN chat_threads t USING(thread_id)
  WHERE a.thread_id = chat_navigation.thread_id AND (
    (json_extract(a.snapshot_json, '$.status') IN ('pending', 'running') AND json_extract(a.snapshot_json, '$.kind') IN ('approval', 'user-input')
      AND (json_extract(t.snapshot_json, '$.activeTurnId') IS NULL OR json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.activeTurnId')))
    OR (json_extract(a.snapshot_json, '$.kind') = 'plan' AND json_extract(a.snapshot_json, '$.status') IN ('done', 'resolved')
      AND json_extract(t.snapshot_json, '$.interactionMode') = 'plan' AND json_extract(t.snapshot_json, '$.latestTurn.state') = 'done'
      AND json_extract(a.snapshot_json, '$.turnId') = json_extract(t.snapshot_json, '$.latestTurn.turnId')))) WHERE thread_id = OLD.thread_id;
        END;

CREATE TRIGGER chat_navigation_session_DELETE AFTER DELETE ON provider_sessions BEGIN
          UPDATE chat_navigation SET starting = EXISTS(SELECT 1 FROM provider_sessions s WHERE s.thread_id = chat_navigation.thread_id AND json_extract(s.snapshot_json, '$.status') = 'starting') WHERE thread_id = OLD.thread_id;
        END;

CREATE TRIGGER chat_navigation_response_INSERT AFTER INSERT ON chat_messages
      WHEN json_extract(NEW.snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(NEW.snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(NEW.snapshot_json, '$.content'), ''))) > 0 AND 1
      BEGIN UPDATE chat_navigation SET response_at = COALESCE(json_extract(NEW.snapshot_json, '$.lastContentAt'), NEW.created_at) WHERE thread_id = NEW.thread_id; END;

CREATE TRIGGER chat_navigation_response_UPDATE AFTER UPDATE ON chat_messages
      WHEN json_extract(NEW.snapshot_json, '$.role') = 'assistant' AND COALESCE(json_extract(NEW.snapshot_json, '$.stream'), 'assistant') = 'assistant' AND length(trim(COALESCE(json_extract(NEW.snapshot_json, '$.content'), ''))) > 0 AND length(trim(COALESCE(json_extract(OLD.snapshot_json, '$.content'), ''))) = 0
      BEGIN UPDATE chat_navigation SET response_at = COALESCE(json_extract(NEW.snapshot_json, '$.lastContentAt'), NEW.created_at) WHERE thread_id = NEW.thread_id; END;

CREATE TRIGGER chat_navigation_user_INSERT AFTER INSERT ON chat_messages
        WHEN json_extract(NEW.snapshot_json, '$.role') = 'user' BEGIN
          UPDATE chat_navigation SET sort_at = COALESCE((SELECT MAX(created_at) FROM chat_messages WHERE thread_id = chat_navigation.thread_id AND json_extract(snapshot_json, '$.role') = 'user'), (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = chat_navigation.thread_id)) WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_user_UPDATE AFTER UPDATE ON chat_messages
        WHEN json_extract(NEW.snapshot_json, '$.role') = 'user' BEGIN
          UPDATE chat_navigation SET sort_at = COALESCE((SELECT MAX(created_at) FROM chat_messages WHERE thread_id = chat_navigation.thread_id AND json_extract(snapshot_json, '$.role') = 'user'), (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = chat_navigation.thread_id)) WHERE thread_id = NEW.thread_id;
        END;

CREATE TRIGGER chat_navigation_user_DELETE AFTER DELETE ON chat_messages
        WHEN json_extract(OLD.snapshot_json, '$.role') = 'user' BEGIN
          UPDATE chat_navigation SET sort_at = COALESCE((SELECT MAX(created_at) FROM chat_messages WHERE thread_id = chat_navigation.thread_id AND json_extract(snapshot_json, '$.role') = 'user'), (SELECT COALESCE(json_extract(snapshot_json, '$.updatedAt'), json_extract(snapshot_json, '$.createdAt')) FROM chat_threads WHERE thread_id = chat_navigation.thread_id)) WHERE thread_id = OLD.thread_id;
        END;

INSERT INTO schema_migrations(version, applied_at) VALUES (1, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (2, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (3, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (4, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (5, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (6, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (7, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (8, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (9, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (10, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (11, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (12, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (13, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (14, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (15, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (16, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (17, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (18, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (19, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (20, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (21, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (22, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (23, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (24, datetime('now'));

INSERT INTO schema_migrations(version, applied_at) VALUES (25, datetime('now'));

INSERT INTO chat_navigation_schema(version) VALUES (1);

INSERT INTO chat_navigation_schema(version) VALUES (2);

