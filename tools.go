package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool names exposed to MCP clients.
const (
	toolConnect      = "ssh_connect"
	toolExec         = "ssh_exec"
	toolSendCommand  = "ssh_send_command"
	toolSendKeys     = "ssh_send_keys"
	toolGetScreen    = "ssh_get_screen"
	toolClearScreen  = "ssh_clear_screen"
	toolResize       = "ssh_resize"
	toolListSessions = "ssh_list_sessions"
	toolListHosts    = "ssh_list_hosts"
	toolReadFile     = "ssh_read_file"
	toolWriteFile    = "ssh_write_file"
	toolEditFile     = "ssh_edit_file"
	toolUpload       = "ssh_upload"
	toolDownload     = "ssh_download"
	toolCloseSession = "ssh_close_session"
)

type connectArgs struct {
	Host   string `json:"host" jsonschema:"Host alias from the allowlist (--allowed-hosts or config.json \"hosts\"); connection details come from ~/.ssh/config. See ssh_list_hosts."`
	Width  int    `json:"width,omitempty" jsonschema:"Initial terminal width in columns, 20..500. Omit for 200."`
	Height int    `json:"height,omitempty" jsonschema:"Initial terminal height in rows, 5..200. Omit for 50."`
}

type sessionArgs struct {
	SessionID string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
}

type screenArgs struct {
	SessionID    string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	IncludeStyle bool   `json:"include_style,omitempty" jsonschema:"Return the screen with ANSI colors and inverse video instead of plain text. Omit for false; set true only when styling carries meaning, e.g. a TUI's selected row, htop's highlight, or a colored diff."`
}

type commandArgs struct {
	SessionID    string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	Command      string `json:"command" jsonschema:"Command to send; a newline is appended so the shell runs it. Non-blocking: the screen is returned after ~3.5s whether or not the command finished."`
	IncludeStyle bool   `json:"include_style,omitempty" jsonschema:"Return the screen with ANSI colors and inverse video instead of plain text. Omit for false; set true only when styling carries meaning, e.g. a TUI's selected row, htop's highlight, or a colored diff."`
}

type execArgs struct {
	SessionID string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	Command   string `json:"command" jsonschema:"Single-line shell command: no newline or carriage return (use ssh_send_command for multi-line or heredoc input). Runs in the session's persistent shell, so cwd and environment carry over."`
	TimeoutMs int    `json:"timeout_ms,omitempty" jsonschema:"How long to wait before returning with the command still running. Omit for 60000; must be 1..600000."`
}

type sendKeysArgs struct {
	SessionID string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	Keys      string `json:"keys" jsonschema:"Raw bytes written to stdin with NO trailing newline. Control characters as JSON escapes: Ctrl-C \"\\u0003\", Ctrl-D \"\\u0004\", Escape \"\\u001b\", Enter \"\\r\". Use ssh_exec or ssh_send_command to run a command line."`
}

type resizeArgs struct {
	SessionID string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	Width     int    `json:"width,omitempty" jsonschema:"New terminal width in columns, 20..500. Omit for 200."`
	Height    int    `json:"height,omitempty" jsonschema:"New terminal height in rows, 5..200. Omit for 50."`
}

type readFileArgs struct {
	SessionID  string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	RemotePath string `json:"remote_path" jsonschema:"Absolute path of the remote file. A leading \"~\" or \"~/\" expands to the remote home, like ssh_upload/ssh_download."`
	Offset     int64  `json:"offset,omitempty" jsonschema:"Byte offset to start reading from; omit for 0. A read with offset > 0 does not unlock ssh_edit_file."`
	Length     int64  `json:"length,omitempty" jsonschema:"Max bytes to return, 1..262144 (256KiB); omit for 262144. More data is reported as truncated."`
}

type writeFileArgs struct {
	SessionID  string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	RemotePath string `json:"remote_path" jsonschema:"Absolute path of the remote file. A leading \"~\" or \"~/\" expands to the remote home. Parent directories are created; an existing file is overwritten."`
	Content    string `json:"content" jsonschema:"Exact bytes to write."`
}

type editFileArgs struct {
	SessionID  string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	RemotePath string `json:"remote_path" jsonschema:"Absolute path of the remote file. A leading \"~\" or \"~/\" expands to the remote home."`
	OldString  string `json:"old_string" jsonschema:"Exact text to replace (whitespace and line breaks matter; a CRLF file is matched as LF). Must be unique unless replace_all is true. Pass \"\" to create a new file with new_string; the file must not exist."`
	NewString  string `json:"new_string" jsonschema:"Replacement text. Pass \"\" to delete old_string. (\"\" for both creates an empty file.)"`
	ReplaceAll bool   `json:"replace_all,omitempty" jsonschema:"Replace every occurrence instead of requiring a unique match (default false)."`
}

type uploadArgs struct {
	SessionID  string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	LocalPath  string `json:"local_path" jsonschema:"Local file or directory. A leading ~/ (or ~\\) expands to the local home directory."`
	RemotePath string `json:"remote_path" jsonschema:"Destination on the remote host; a leading ~/ expands to the remote home. Single file: an existing directory or trailing \"/\" means copy into it under its own name, otherwise this is the target file name. Directory: its contents are copied here, with no extra level."`
}

type downloadArgs struct {
	SessionID  string `json:"session_id" jsonschema:"Session ID returned by ssh_connect. The session must still be active."`
	RemotePath string `json:"remote_path" jsonschema:"Remote file or directory; a leading ~/ expands to the remote home."`
	LocalPath  string `json:"local_path" jsonschema:"Destination on the local host; a leading ~/ (or ~\\) expands to the local home. Single file: an existing directory or trailing separator means copy into it under its own name, otherwise this is the target file name. Directory: its contents are copied here, with no extra level."`
}

// ptr returns a pointer to v, for the optional JSON Schema bounds and the
// annotation hints the SDK models as pointers.
func ptr[T any](v T) *T { return &v }

// bound is an inclusive numeric range for one input property; a nil side is
// left open.
type bound struct{ min, max *float64 }

// inputSchema infers T's schema from its json/jsonschema tags and applies the
// given bounds, so out-of-range values are rejected by schema validation
// instead of being silently clamped by the handler.
func inputSchema[T any](bounds map[string]bound) *jsonschema.Schema {
	schema, err := jsonschema.For[T](nil)
	if err != nil {
		panic(fmt.Sprintf("ssh-mcp: input schema: %v", err))
	}
	for name, b := range bounds {
		prop, ok := schema.Properties[name]
		if !ok {
			panic(fmt.Sprintf("ssh-mcp: input schema: unknown property %q", name))
		}
		prop.Minimum, prop.Maximum = b.min, b.max
	}
	return schema
}

// textResult builds a successful CallToolResult containing only the given
// text.
func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}

// errorResult builds an error CallToolResult with the IsError flag set so the
// MCP client can distinguish failures from regular output.
func errorResult(format string, args ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}},
		IsError: true,
	}
}

// registerTools wires every MCP tool exposed by the server onto the manager.
func registerTools(server *mcp.Server, mgr *SSHManager) {
	mcp.AddTool(server, &mcp.Tool{
		Name:  toolConnect,
		Title: "Connect SSH host",
		Description: "Connect to an allowlisted SSH host by alias and open an interactive shell. " +
			"Connection details come from ~/.ssh/config; aliases outside the allowlist " +
			"(--allowed-hosts or config.json \"hosts\") are rejected -- call ssh_list_hosts for valid ones. " +
			"width/height set the initial terminal size (default 200x50). " +
			"Returns the session ID that every tool except ssh_list_hosts and ssh_list_sessions requires. " +
			"Prefer ssh_exec for commands that should finish; ssh_send_command is non-blocking.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(false),
			OpenWorldHint:   ptr(true),
		},
		InputSchema: inputSchema[connectArgs](map[string]bound{
			"width":  {min: ptr(float64(minTermWidth)), max: ptr(float64(maxTermWidth))},
			"height": {min: ptr(float64(minTermHeight)), max: ptr(float64(maxTermHeight))},
		}),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args connectArgs) (*mcp.CallToolResult, any, error) {
		sessionID, err := mgr.ConnectWithSize(args.Host, args.Width, args.Height)
		if err != nil {
			return errorResult("Failed to connect: %v", err), nil, nil
		}
		return textResult(fmt.Sprintf("Connected successfully. Session ID: %s", sessionID)), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolExec,
		Title: "Run command (blocking)",
		Description: "Run one shell command in the session's persistent shell (cwd and environment carry over) " +
			"and BLOCK until it finishes or timeout_ms elapses. " +
			"Returns clean output (ANSI stripped, prompt and echo removed) plus its exit code; " +
			"in-place line redraws such as progress bars are collapsed to the line a terminal would have shown. " +
			"On timeout the command is NOT killed: you get a notice and a plain-text screen snapshot -- poll with " +
			"ssh_get_screen, call ssh_exec again, or interrupt with ssh_send_keys (Ctrl-C = \"\\u0003\"). " +
			"Do not use it for interactive full-screen programs (vim, less, htop, mysql REPL) -- they never " +
			"finish; use ssh_send_command + ssh_send_keys. " +
			"Only one ssh_exec may run per session at a time.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			OpenWorldHint:   ptr(true),
		},
		InputSchema: inputSchema[execArgs](map[string]bound{
			"timeout_ms": {min: ptr(1.0), max: ptr(float64(maxExecTimeout / time.Millisecond))},
		}),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args execArgs) (*mcp.CallToolResult, any, error) {
		timeout := time.Duration(args.TimeoutMs) * time.Millisecond
		res, err := mgr.Exec(args.SessionID, args.Command, timeout)
		if err != nil {
			return errorResult("Failed to exec: %v", err), nil, nil
		}
		if !res.Completed {
			return textResult(fmt.Sprintf(
				"Command did not complete within %s and is STILL RUNNING in the shell. "+
					"It was not killed. Poll with ssh_get_screen, interrupt with ssh_send_keys "+
					"(Ctrl-C = \"\\u0003\"), or call ssh_exec again with a larger timeout_ms.\n\n"+
					"Current screen:\n%s",
				res.Duration.Round(time.Millisecond), res.Screen)), nil, nil
		}
		return textResult(fmt.Sprintf("exit_code=%d duration=%s\n%s",
			res.ExitCode, res.Duration.Round(time.Millisecond), res.Output)), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolSendCommand,
		Title: "Send command (non-blocking)",
		Description: "Send a command (a newline is appended) and return the rendered screen after a ~3.5s settle delay. " +
			"NON-BLOCKING: the command may still be running when this returns. " +
			"Use it for interactive programs (vim, less, htop, mysql REPL, tmux) or fire-and-forget launches; " +
			"prefer ssh_exec for anything that should finish. " +
			"To wait, sleep on your own side and poll ssh_get_screen -- do not prefix \"sleep N;\" to the command. " +
			"Sending another command before the previous one finishes queues it in the shell's stdin and garbles output. " +
			"To keep output off the screen, redirect to a file and read it back with ssh_read_file. " +
			"The screen comes back as plain text; pass include_style=true when colors or inverse video carry meaning " +
			"(a TUI's selected row, htop's highlight, a colored diff). " +
			"Fails while an ssh_exec is in flight.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args commandArgs) (*mcp.CallToolResult, any, error) {
		screen, err := mgr.SendCommand(args.SessionID, args.Command, args.IncludeStyle)
		if err != nil {
			return errorResult("Failed to send command: %v", err), nil, nil
		}
		return textResult(screen), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolSendKeys,
		Title: "Send raw keys",
		Description: "Write raw bytes to the shell's stdin with NO trailing newline, for control characters and " +
			"TUI navigation: Ctrl-C (\"\\u0003\"), Ctrl-D (\"\\u0004\"), Escape (\"\\u001b\"), arrow keys, Enter (\"\\r\"). " +
			"To run a command line use ssh_exec or ssh_send_command. " +
			"Returns immediately; read the result with ssh_get_screen.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args sendKeysArgs) (*mcp.CallToolResult, any, error) {
		if err := mgr.SendKeys(args.SessionID, args.Keys); err != nil {
			return errorResult("Failed to send keys: %v", err), nil, nil
		}
		return textResult("Keys sent"), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolGetScreen,
		Title: "Get terminal screen",
		Description: "Return the session's rendered screen after a ~2.5s settle delay. " +
			"The screen is plain text (ANSI styling removed); pass include_style=true to get colors and inverse video " +
			"back when styling carries meaning (a TUI's selected row, htop's highlight, a colored diff). " +
			"Use it to poll output from ssh_send_command or from an ssh_exec that timed out; " +
			"repeat until you see the shell prompt or the expected output.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: ptr(false),
			OpenWorldHint:   ptr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args screenArgs) (*mcp.CallToolResult, any, error) {
		screen, err := mgr.GetScreen(args.SessionID, args.IncludeStyle)
		if err != nil {
			return errorResult("Failed to get screen: %v", err), nil, nil
		}
		return textResult(screen), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolClearScreen,
		Title: "Clear local screen",
		Description: "Clear the LOCAL emulator's screen and scrollback for a session. " +
			"Nothing is sent to the remote host and the running shell's state is untouched; " +
			"only what ssh_get_screen and ssh_send_command render is reset.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(false),
			IdempotentHint:  true,
			OpenWorldHint:   ptr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args sessionArgs) (*mcp.CallToolResult, any, error) {
		if err := mgr.ClearScreen(args.SessionID); err != nil {
			return errorResult("Failed to clear screen: %v", err), nil, nil
		}
		return textResult("Screen cleared"), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolResize,
		Title: "Resize terminal",
		Description: "Resize a session's terminal and send SIGWINCH so full-screen apps redraw. " +
			"width 20..500 (omit for 200), height 5..200 (omit for 50). Returns the applied size.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(false),
			IdempotentHint:  true,
			OpenWorldHint:   ptr(true),
		},
		InputSchema: inputSchema[resizeArgs](map[string]bound{
			"width":  {min: ptr(float64(minTermWidth)), max: ptr(float64(maxTermWidth))},
			"height": {min: ptr(float64(minTermHeight)), max: ptr(float64(maxTermHeight))},
		}),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args resizeArgs) (*mcp.CallToolResult, any, error) {
		w, h, err := mgr.Resize(args.SessionID, args.Width, args.Height)
		if err != nil {
			return errorResult("Failed to resize: %v", err), nil, nil
		}
		return textResult(fmt.Sprintf("Resized session to %dx%d", w, h)), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolListSessions,
		Title: "List sessions",
		Description: "List known sessions as `[active|inactive] <session_id> (<width>x<height>)`. " +
			"Every tool except ssh_list_sessions and ssh_list_hosts needs an active session; " +
			"inactive ones are dead remotes awaiting automatic cleanup and return an error. " +
			"ssh_close_session also accepts inactive sessions.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: ptr(false),
			OpenWorldHint:   ptr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
		sessions := mgr.ListSessions()
		if len(sessions) == 0 {
			return textResult("No SSH sessions"), nil, nil
		}
		lines := make([]string, 0, len(sessions))
		for _, s := range sessions {
			state := "active"
			if !s.Active {
				state = "inactive"
			}
			lines = append(lines, fmt.Sprintf("[%s] %s (%dx%d)", state, s.ID, s.Width, s.Height))
		}
		return textResult("SSH sessions:\n" + strings.Join(lines, "\n")), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolListHosts,
		Title: "List allowed hosts",
		Description: "List the allowlisted host aliases as `alias: user@hostname:port`, resolved from ~/.ssh/config. " +
			"Only these aliases are accepted by ssh_connect; with no allowlist configured the list is empty " +
			"and every connect is rejected.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: ptr(false),
			OpenWorldHint:   ptr(false),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args struct{}) (*mcp.CallToolResult, any, error) {
		hosts := mgr.ListHosts()
		if len(hosts) == 0 {
			return textResult("No configured hosts"), nil, nil
		}
		return textResult("Available hosts:\n" + strings.Join(hosts, "\n")), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolReadFile,
		Title: "Read remote file",
		Description: "Read a remote file over SFTP and return its exact bytes -- no prompt, ANSI, or wrapping noise, " +
			"and the interactive session is untouched. " +
			"Up to 256KiB per call; page larger files with offset/length (the reply says when it was truncated). " +
			"A read from offset 0 unlocks ssh_edit_file even when the reply is truncated; a read starting at a later " +
			"offset does not. A leading \"~\" or \"~/\" expands to the remote home.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			DestructiveHint: ptr(false),
			OpenWorldHint:   ptr(true),
		},
		InputSchema: inputSchema[readFileArgs](map[string]bound{
			"offset": {min: ptr(0.0)},
			"length": {min: ptr(1.0), max: ptr(float64(maxRemoteReadBytes))},
		}),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args readFileArgs) (*mcp.CallToolResult, any, error) {
		content, truncated, err := mgr.ReadFile(args.SessionID, args.RemotePath, args.Offset, args.Length)
		if err != nil {
			return errorResult("Failed to read file: %v", err), nil, nil
		}
		if truncated {
			return textResult(content + "\n\n[truncated: more data available; continue with a larger offset to see the rest. ssh_edit_file is already unlocked.]"), nil, nil
		}
		return textResult(content), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolWriteFile,
		Title: "Write remote file",
		Description: "Write exact bytes to a remote file over SFTP, creating parent directories and overwriting any " +
			"existing file; the interactive session is untouched. Prefer it over here-docs or `echo >` through the shell. " +
			"A leading \"~\" or \"~/\" expands to the remote home. A write does not count as a read: ssh_edit_file still requires ssh_read_file first.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			IdempotentHint:  true,
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args writeFileArgs) (*mcp.CallToolResult, any, error) {
		result, err := mgr.WriteFile(args.SessionID, args.RemotePath, args.Content)
		if err != nil {
			return errorResult("Failed to write file: %v", err), nil, nil
		}
		return textResult(result), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolEditFile,
		Title: "Edit remote file",
		Description: "Edit a remote file over SFTP by exact find-and-replace: old_string becomes new_string. " +
			"An empty old_string creates the file (it must not exist); an empty new_string deletes old_string. " +
			"The match must be exact -- whitespace, indentation, line breaks -- and unique unless replace_all is true, " +
			"otherwise the edit is rejected so you can add more context. " +
			"You must read the file with ssh_read_file first (a read from offset 0); the reply warns if the file " +
			"changed on the remote since then, and the edit is refused if it would leave the content unchanged. " +
			"Line endings are preserved. For whole-file rewrites use ssh_write_file; for renames/moves use ssh_exec with mv.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args editFileArgs) (*mcp.CallToolResult, any, error) {
		result, err := mgr.EditFile(args.SessionID, args.RemotePath, args.OldString, args.NewString, args.ReplaceAll)
		if err != nil {
			// Match-failure and guard messages are returned verbatim (no
			// "Failed to edit:" prefix) so they read exactly like the editor.
			return errorResult("%s", err.Error()), nil, nil
		}
		return textResult(result), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolUpload,
		Title: "Upload to remote",
		Description: "Upload a local file or directory to the remote host over SFTP (recursive; symlinks are followed). " +
			"A single file is copied into remote_path when that is an existing directory or ends with \"/\", keeping its " +
			"own name; otherwise remote_path is the target file name. " +
			"A local directory's CONTENTS are copied into remote_path -- no extra directory level. " +
			"Parent directories are created, existing files are overwritten, and file modes are preserved. " +
			"A leading \"~/\" in either path is expanded (remote to the login user's home).",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			IdempotentHint:  true,
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args uploadArgs) (*mcp.CallToolResult, any, error) {
		result, err := mgr.Upload(args.SessionID, args.LocalPath, args.RemotePath)
		if err != nil {
			return errorResult("Failed to upload: %v", err), nil, nil
		}
		return textResult(result), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolDownload,
		Title: "Download from remote",
		Description: "Download a remote file or directory from the remote host over SFTP (recursive; symlinks are followed). " +
			"A single file is copied into local_path when that is an existing directory or ends with a path separator, " +
			"keeping its own name; otherwise local_path is the target file name. " +
			"A remote directory's CONTENTS are copied into local_path -- no extra directory level. " +
			"Parent directories are created, existing files are overwritten, and file modes are preserved. " +
			"A leading \"~/\" in either path is expanded to the respective home directory.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			IdempotentHint:  true,
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args downloadArgs) (*mcp.CallToolResult, any, error) {
		result, err := mgr.Download(args.SessionID, args.RemotePath, args.LocalPath)
		if err != nil {
			return errorResult("Failed to download: %v", err), nil, nil
		}
		return textResult(result), nil, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:  toolCloseSession,
		Title: "Close session",
		Description: "Close a session and release its connection. Inactive sessions can be closed too; " +
			"an unknown session ID is an error, so closing twice fails.",
		Annotations: &mcp.ToolAnnotations{
			DestructiveHint: ptr(true),
			OpenWorldHint:   ptr(true),
		},
	}, func(ctx context.Context, req *mcp.CallToolRequest, args sessionArgs) (*mcp.CallToolResult, any, error) {
		if err := mgr.CloseSession(args.SessionID); err != nil {
			return errorResult("Failed to close session: %v", err), nil, nil
		}
		return textResult(fmt.Sprintf("Session %s closed successfully", args.SessionID)), nil, nil
	})
}
