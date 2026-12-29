package contracts

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

// ParseMigratedRelayRequest enables only complete migrated method contracts.
// Unknown methods must gain their original schema before production dispatch.
func ParseMigratedRelayRequest(data []byte) (Request, error) {
	o := readSchemaObject(data)
	value := Request{Kind: o.oneOf("kind", "request"), ID: o.text("id", 1, -1), Method: o.text("method", 1, -1)}
	if raw, exists := o.fields["host"]; exists {
		host, err := parseExecutionHost(raw)
		o.accept("host", err)
		if err == nil {
			value.Host, _ = json.Marshal(host)
		}
	}
	if raw, exists := o.fields["pluginPolicy"]; exists {
		policy, err := ParsePluginPolicy(raw)
		o.accept("pluginPolicy", err)
		if err == nil {
			value.PluginPolicy, _ = json.Marshal(policy)
		}
	}
	if IsRemoteChatExecutionMethod(value.Method) {
		params, err := parseRemoteChatExecutionRequest(value.Method, o.fields["params"])
		o.accept("params", err)
		value.Params = params
		return value, o.err
	}
	if IsRemoteTerminalMethod(value.Method) {
		in, err := parseRemoteTerminalInput(value.Method, o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(in)
		return value, o.err
	}
	if IsRemoteScriptMethod(value.Method) {
		params, err := parseRemoteScriptRequest(value.Method, o.fields["params"])
		o.accept("params", err)
		value.Params = params
		return value, o.err
	}
	switch value.Method {
	case "chatNavigation.list":
		var input ChatListRead
		err := json.Unmarshal(o.fields["params"], &input)
		o.accept("params", err)
		if err == nil && !input.Valid() {
			o.fail("params", "invalid Worktree history cursor")
		}
		value.Params, _ = json.Marshal(input)
	case "chat.thread.get":
		params := readSchemaObject(o.fields["params"])
		params.text("worktreeId", 1, -1)
		params.text("threadId", 1, -1)
		o.accept("params", params.err)
		value.Params = o.fields["params"]
	case "chat.attachments.readImageChunk":
		var input ChatImageChunkInput
		err := json.Unmarshal(o.fields["params"], &input)
		o.accept("params", err)
		if err == nil && !input.Valid() {
			o.fail("params", "invalid Chat image chunk")
		}
		value.Params, _ = json.Marshal(input)
	case "chat.archived.list":
		o.accept("params", ParseEmptySessionInput(o.fields["params"]))
		value.Params = json.RawMessage(`{}`)
	case "chat.archived.delete":
		input, err := ParseArchivedChatDeleteInput(o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(input)
	case "chat.manage":
		input, err := ParseChatManageInput(o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(input)
	case "project.list":
		o.accept("params", ParseProjectListInput(o.fields["params"]))
		value.Params = json.RawMessage(`{}`)
	case "worktree.remove.inspect":
		id, err := ParseChatViewGetInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(map[string]string{"worktreeId": id})
		}

	case "project.add":
		input, err := ParseProjectAddInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "project.directory.resolve", "project.directory.list":
		path, err := ParseProjectDirectoryInput(o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(map[string]string{"path": path})
	case "project.create":
		input, err := ParseProjectCreateInput(o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(input)
	case "script.discover":
		id, err := ParseChatViewGetInput(o.fields["params"])
		o.accept("params", err)
		value.Params, _ = json.Marshal(map[string]string{"worktreeId": id})
	case "project.clone":
		input, err := ParseProjectCloneInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "project.folder.clone":
		input, err := ParseProjectFolderCloneInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "project.folder.discard":
		input, err := ParseProjectFolderDiscardInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "project.sync", "project.remove.inspect":
		id, err := ParseProjectIdentityInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(map[string]string{"projectId": id})
		}

	case "provider.update":
		_, err := ParseProviderConfigurationRequest(value.Method, o.fields["params"])
		o.accept("params", err)
		value.Params = o.fields["params"]
	case "provider.refresh":
		_, err := ParseProviderRefreshRequest(value.Method, o.fields["params"])
		o.accept("params", err)
		value.Params = o.fields["params"]
	case "provider.accounts.add":
		input, err := ParseProviderAccountAddInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "provider.accounts.rename":
		input, err := ParseProviderAccountRenameInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "provider.accounts.arrange":
		input, err := ParseProviderAccountRotationInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "provider.accounts.cancelAdd", "provider.accounts.loginProgress":
		input, err := ParseProviderAccountMutationInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "provider.accounts.loginInput":
		input, err := ParseProviderAccountLoginInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}

	case "provider.accounts.remove", "provider.accounts.reauthenticate":
		input, err := ParseProviderAccountTargetInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "provider.accounts.select":
		input, err := ParseProviderAccountSelectionInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "worktree.createOptions", "worktree.references.search", "worktree.create":
		params := readSchemaObject(o.fields["params"])
		params.text("projectId", 1, -1)
		o.accept("params", params.err)
		value.Params = o.fields["params"]
	case "worktree.detach.inspect":
		params := readSchemaObject(o.fields["params"])
		params.text("worktreeId", 1, -1)
		o.accept("params", params.err)
		value.Params = o.fields["params"]
	case "worktree.update":
		input, err := ParseWorktreeUpdateInput(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(input)
		}
	case "plugins.sync":
		policy, err := ParsePluginPolicy(o.fields["params"])
		o.accept("params", err)
		if err == nil {
			value.Params, _ = json.Marshal(policy)
		}
	case "chatNavigation.getSnapshot", "provider.list", "provider.accounts.list", "sshRelay.status", "sshRelay.stop", "sshRelay.stopIfIdle", SSHHostPortsMethod:
		o.accept("params", ParseEmptySessionInput(o.fields["params"]))
		value.Params = json.RawMessage(`{}`)
	default:
		if IsSourceControlMethod(value.Method) {
			var input SourceControlRequest
			err := json.Unmarshal(o.fields["params"], &input)
			o.accept("params", err)
			if err == nil && input.WorktreeID != "" {
				value.Params = o.fields["params"]
			} else if err == nil {
				o.fail("params", "missing Worktree")
			}
		} else if IsFileRelayMethod(value.Method) {
			input, err := ParseFileRequest(value.Method, o.fields["params"])
			o.accept("params", err)
			if err == nil {
				if value.Method == "files.searchChatPaths" {
					// An empty query is meaningful and must survive relay normalization.
					value.Params = o.fields["params"]
				} else {
					value.Params, _ = json.Marshal(input)
				}
			}
		} else {
			o.fail("method", "unported or invalid Relay method")
		}
	}
	return value, o.err
}

type RemoteRelayStopResult struct {
	RemoteRelayStatus
	Stopped bool `json:"stopped"`
}

func ParseMigratedRelayResult(method string, data []byte) (any, error) {
	if IsRemoteChatExecutionMethod(method) {
		return parseRemoteChatExecutionResult(method, data)
	}
	switch method {
	case "terminal.frame":
		var frame TerminalFrame
		err := json.Unmarshal(data, &frame)
		if err == nil && (len(frame.Data) > 256<<10 || frame.Cols < 1 || frame.Cols > 1000 || frame.Rows < 1 || frame.Rows > 500) {
			err = errors.New("invalid remote terminal frame")
		}
		return &frame, err
	case "terminal.link.check":
		var available bool
		err := json.Unmarshal(data, &available)
		return available, err
	case "terminal.link":
		var link TerminalLink
		if err := json.Unmarshal(data, &link); err != nil {
			return nil, err
		}
		address, err := url.Parse(link.URL)
		switch link.Kind {
		case "url":
			if err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Host == "" {
				return nil, errors.New("invalid SSH Terminal link")
			}
		case "file", "directory", "worktree":
			if link.WorktreeID == "" || link.RelativePath == "" {
				return nil, errors.New("invalid SSH Terminal link")
			}
		default:
			return nil, errors.New("invalid SSH Terminal link")
		}
		return link, nil
	case "terminal.close":
		var result *TerminalCloseResult
		err := json.Unmarshal(data, &result)
		if err == nil && result == nil {
			err = errors.New("missing SSH Terminal close acknowledgement")
		}
		return result, err
	case "chatNavigation.getSnapshot":
		var result ChatNavigationSnapshot
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, err
		}
		if result.RuntimeInstanceID == "" || result.Items == nil {
			return nil, errors.New("invalid remote Agent snapshot")
		}
		for _, item := range result.Items {
			if err := item.Validate(); err != nil {
				return nil, err
			}
		}
		return &result, nil
	case "chatNavigation.list":
		var result ChatListResult
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.thread.get":
		var result ChatThreadSnapshot
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.attachments.readImageChunk":
		var result []byte
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, err
		}
		if len(result) == 0 || len(result) > ChatImageRelayChunkBytes {
			return nil, errors.New("invalid Chat image chunk size")
		}
		return result, nil
	case "chat.archived.list":
		var result ArchivedChatListResult
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.archived.delete":
		var result ArchivedChatDeleteResult
		err := json.Unmarshal(data, &result)
		return &result, err
	case "chat.manage":
		var result ChatManageResult
		err := json.Unmarshal(data, &result)
		return &result, err
	case "project.list":
		return ParseProjectList(data)
	case "worktree.remove.inspect":
		return ParseWorktreeRemoveInspection(data)
	case "project.add":
		return ParseProjectAddResult(data)
	case "project.directory.resolve":
		return ParseRemoteProjectDirectory(data)
	case "project.directory.list":
		return ParseProjectDirectoryListing(data)
	case "script.discover":
		var result ScriptDiscoverResult
		err := json.Unmarshal(data, &result)
		return &result, err
	case "project.folder.clone":
		return ParseProjectFolder(data)
	case "project.folder.discard":
		return nil, nil
	case "project.clone", "project.create", "project.sync":
		return ParseProjectWithWorktrees(data)
	case "project.remove.inspect":
		return ParseProjectRemoveInspection(data)

	case "provider.accounts.add", "provider.accounts.reauthenticate":
		return ParseProviderAccountLoginResult(data)
	case "provider.accounts.cancelAdd":
		return ParseProviderAccountCancelResult(data)
	case "provider.accounts.loginProgress":
		return ParseProviderAccountLoginProgress(data)

	case "provider.accounts.select", "provider.accounts.remove", "provider.accounts.rename", "provider.accounts.arrange":
		return ParseProviderAccountState(data)
	case "provider.update":
		return ParseProviderSettingsEntry(data)
	case "provider.list", "provider.refresh":
		return ParseProviderSettingsList(data)
	case "provider.accounts.list":
		return ParseProviderAccountList(data)
	case "worktree.createOptions":
		return parseWorktreeRelayResponse[WorktreeCreateOptions](data)
	case "worktree.references.search":
		return parseWorktreeRelayResponse[WorktreeReferenceResult](data)
	case "worktree.create":
		var result WorktreeCreateResult
		if err := json.Unmarshal(data, &result); err != nil {
			return nil, err
		}
		o := readSchemaObject(data)
		project, err := ParseProjectWithWorktrees(o.fields["project"])
		if err != nil {
			return nil, err
		}
		worktree, err := ParseWorktree(o.fields["worktree"])
		if err != nil {
			return nil, err
		}
		if worktree.ProjectID != project.Project.ID {
			return nil, fmt.Errorf("Worktree belongs to another Project")
		}
		result.Project, result.Worktree = *project, *worktree
		return &result, nil
	case "worktree.detach.inspect":
		return ParseWorktreeRemoveInspection(data)
	case "worktree.update":
		return ParseWorktree(data)
	case "sshRelay.status":
		return ParseRemoteRelayStatus(data)
	case SSHHostPortsMethod:
		var ports []SSHHostPort
		if err := json.Unmarshal(data, &ports); err != nil {
			return nil, err
		}
		for _, port := range ports {
			if port.Port < 1 || port.Port > 65535 || !forwardHostname.MatchString(port.Host) {
				return nil, fmt.Errorf("invalid SSH host port")
			}
		}
		return ports, nil
	case "sshRelay.stopIfIdle":
		o := readSchemaObject(data)
		status, err := ParseRemoteRelayStatus(data)
		o.accept("status", err)
		stopped := o.boolean("stopped")
		if o.err != nil {
			return nil, o.err
		}
		return &RemoteRelayStopResult{RemoteRelayStatus: *status, Stopped: stopped}, nil
	case "terminal.reattach", "terminal.attach", "terminal.resize", "terminal.theme", "terminal.input", "terminal.clear", "terminal.signal", "plugins.sync", "sshRelay.stop", "provider.accounts.loginInput":
		if !bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return nil, fmt.Errorf("invalid %s result", method)
		}
		return nil, nil
	default:
		if IsSourceControlMethod(method) {
			return parseSourceControlResult(method, data)
		}
		if IsFileRelayMethod(method) {
			return ParseFileResult(method, data)
		}
		if IsRemoteScriptMethod(method) {
			return parseRemoteScriptResult(method, data)
		}
		return nil, fmt.Errorf("unported or invalid Relay result method %s", method)
	}
}

func parseWorktreeRelayResponse[T any](data []byte) (*T, error) {
	var result T
	err := json.Unmarshal(data, &result)
	return &result, err
}
