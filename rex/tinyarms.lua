-- tinyarms: coding agents side by side in Rex, each in its own git worktree.
--
-- init.lua loads it with one line, which install.sh adds:
--
--   require("tinyarms")
--
-- Settings come from two files in ~/.config/tinyarms:
--
--   install.lua   written by install.sh on every install: where the tinyarms
--                 and rex commands are, and its --guard-close flag
--   settings.lua  yours: created once with commented examples, never
--                 overwritten. What you set here wins.
--
-- Settings, all optional:
--
--   bin          path to the tinyarms CLI (default ~/.local/bin/tinyarms)
--   rex          path to the rex CLI, for processes Rex starts without it on
--                their PATH
--   home         where workspaces live (default $TINYARMS_HOME or ~/rex-workspaces)
--   keys         true for the default shortcuts, false for none, or a table
--                such as { new = "ctrl+cmd+n", jump = false } to change some
--   guard_close  true to make cmd+w and alt+cmd+w refuse to close a workspace
--                tab with unsaved work (default false; replaces Rex's own
--                bindings for those keys)
--   stale_days   days without activity before a tab's label ends in 🕒
--                (default 3)
--   subagents    true to give each running Claude Code or fx subagent a
--                minimized floating pane in its workspace tab (default false)
--   background   false to skip the background process that keeps tab labels,
--                closed tabs and the list of running agents up to date
--                (default true)
--
-- The logic lives in the tinyarms CLI. These actions open it in a floating popup.

local terminal = "com.superlogical.terminal"

local default_keys = {
  new = "ctrl+cmd+n",
  jump = "ctrl+cmd+g",   -- not ctrl+cmd+j: something outside Rex swallows that one
  archive = "ctrl+cmd+a",
  restore = "ctrl+cmd+r",
  add_repo = false,
}

local function setup(opts)
  local home = os.getenv("HOME")
  local bin = opts.bin or (home .. "/.local/bin/tinyarms")
  local ws_home = opts.home or os.getenv("TINYARMS_HOME") or (home .. "/rex-workspaces")
  -- TINYARMS_REX_CLI is where the rex CLI is, for the commands that run it
  -- (popups, and some steps of background processes). TINYARMS_REX would
  -- name a stand-in for Rex, which turns the socket off.
  local env = { TINYARMS_HOME = ws_home, TINYARMS_REX_CLI = opts.rex,
                TINYARMS_STALE_DAYS = opts.stale_days and tostring(opts.stale_days),
                TINYARMS_SUBAGENTS = opts.subagents and "1" or nil }
  local last_tab = ws_home .. "/.tinyarms/last-tab.json"

  -- The directory of the focused pane, so New Workspace can offer its repo first.
  local function focused_cwd(ctx)
    if not ctx.block_id then return nil end
    local p = rex.block.call(terminal, "process", { block_id = ctx.block_id })
    if p and p.foreground and p.foreground.cwd then return p.foreground.cwd end
    local d = rex.block.call(terminal, "pwd", { block_id = ctx.block_id })
    return d and d.pwd or nil
  end

  local function popup(ctx, sub, result)
    local cwd = focused_cwd(ctx) or home
    -- The tab the user is in, so Archive knows which workspace they mean.
    local view = rex.session.view{}
    local window_id = view and view.active_window_id or ""
    local _, err = rex.session.new_layer{
      bounds = { 0.15, 0.15, 0.7, 0.6 },
      focus = true,
      layout = rex.layout.block{
        flavor = terminal .. ".shell",
        label = "tinyarms " .. sub,
        options = {
          cwd = cwd,
          command = {
            "env",
            "TINYARMS_HOME=" .. ws_home,
            "TINYARMS_REX_CLI=" .. (opts.rex or ""),
            "WS_CWD=" .. cwd,
            "WS_WINDOW=" .. window_id,
            "WS_RESULT=" .. (result or ""),
            bin, "ui", sub,
          },
        },
      },
    }
    if err ~= nil then error(err, 0) end
  end

  rex.action{
    name = "tinyarms_new",
    title = "New Workspace",
    description = "Open a git worktree on a new branch, an existing branch or a PR, running the agent you pick",
    category = "tinyarms",
    keywords = "tinyarms worktree branch",
    -- The popup records the tab it creates. The action returns at once
    -- because the app ignores the keyboard while an action runs; Go to New
    -- Workspace (ctrl+cmd+g) switches there.
    run = function(ctx) popup(ctx, "new", last_tab) end,
  }

  rex.action{
    name = "tinyarms_jump",
    title = "Go to New Workspace",
    description = "Switch to the workspace tab last created or restored",
    category = "tinyarms",
    keywords = "tinyarms jump switch last new restored tab",
    run = function(ctx)
      local f = io.open(last_tab, "r")
      if not f then error("no workspace created yet", 0) end
      local tab = rex.json.decode(f:read("*a"))
      f:close()
      if not (tab and tab.session_id and tab.window_id) then error("no workspace created yet", 0) end
      rex.client.queue("session.select", { session_id = tab.session_id, window_id = tab.window_id })
    end,
  }

  rex.action{
    name = "tinyarms_archive",
    title = "Archive Workspace",
    description = "Save unsaved work, remove this workspace's worktree, keep the branch",
    category = "tinyarms",
    keywords = "tinyarms worktree close",
    run = function(ctx) popup(ctx, "archive") end,
  }

  rex.action{
    name = "tinyarms_restore",
    title = "Restore Workspace",
    description = "Bring back an archived workspace and resume its agent",
    category = "tinyarms",
    keywords = "tinyarms worktree reopen history",
    run = function(ctx) popup(ctx, "restore", last_tab) end,
  }

  rex.action{
    name = "tinyarms_add_repo",
    title = "Add Repo to Workspaces",
    description = "Add a repo folder to the New Workspace picker",
    category = "tinyarms",
    keywords = "tinyarms worktree onboard register folder",
    run = function(ctx) popup(ctx, "add-repo") end,
  }

  -- Keys
  if opts.keys ~= false then
    local keys = {}
    for k, v in pairs(default_keys) do keys[k] = v end
    if type(opts.keys) == "table" then
      for k, v in pairs(opts.keys) do keys[k] = v end
    end
    local actions = { new = "tinyarms_new", jump = "tinyarms_jump", archive = "tinyarms_archive", restore = "tinyarms_restore", add_repo = "tinyarms_add_repo" }
    for k, action in pairs(actions) do
      if keys[k] then rex.bind(keys[k], action) end
    end
  end

  -- Close guard: closing a workspace tab with unsaved work is refused and
  -- opens the Archive prompt instead. A tab closes only when the check ran
  -- and found it safe; a check that failed keeps the tab open and reports
  -- why. Closes that skip these keys, like the tab's close button, can't be
  -- intercepted; tinyarms handles them afterwards.
  if opts.guard_close then
    -- The tab holding block_id, how many panes it has, and the kind of layer
    -- the block is in. Floating layers, like a popup, aren't panes: closing
    -- the last pane closes the tab even with one open, and closing a popup
    -- never closes the tab.
    local function window_of(view, block_id)
      for _, w in ipairs(view.windows or {}) do
        local n, kind = 0, nil
        for _, layer in ipairs(w.layers or {}) do
          for _, b in ipairs(layer.blocks or {}) do
            if layer.kind == "tiled" then n = n + 1 end
            if b.block_id == block_id then kind = layer.kind end
          end
        end
        if kind then return w, n, kind end
      end
    end

    local check_seconds = 10

    rex.action{
      name = "tinyarms_guard_close",
      title = "Close (Checking Workspaces)",
      description = "Close, but refuse to close a workspace tab that has unsaved work",
      category = "tinyarms",
      args = { action = "string?" },
      run = function(ctx, args)
        local action = args.action or "client.close"
        local view, view_err = rex.session.view{}
        if not view then
          error("tinyarms: not closed, Rex couldn't list this session's tabs: " .. view_err
            .. ". A tab's close button still closes it.", 0)
        end
        local w, panes, kind
        if ctx.block_id then w, panes, kind = window_of(view, ctx.block_id) end
        local closes_tab = action == "client.tab.close" or (kind == "tiled" and panes <= 1)
        if w and closes_tab then
          local r, err = rex.exec({ bin, "check-close", w.window_id }, { timeout = check_seconds, env = env })
          if r and r.code == 3 then
            popup(ctx, "close-guard")
            return
          end
          if not (r and r.ok) then
            local why
            if not r then
              why = "didn't run: " .. err
            elseif r.timed_out then
              why = "took longer than " .. check_seconds .. " seconds"
            else
              why = "failed with exit " .. r.code .. ": " .. r.stderr:gsub("%s+$", "")
            end
            error("tinyarms: tab not closed, its check for unsaved work " .. why
              .. ". The tab's close button still closes it.", 0)
          end
        end
        rex.client.queue(action)
      end,
    }

    rex.bind("cmd+w", "tinyarms_guard_close", { action = "client.close" })
    rex.bind("alt+cmd+w", "tinyarms_guard_close", { action = "client.tab.close" })
  end

  -- Background: tab labels with PR state, and handling of tabs closed outside
  -- Archive. It exits at once if a copy is already running, so reloading the
  -- config is safe.
  if opts.background ~= false then
    -- tinyarms start detaches them from Rex, which can kill processes it started.
    -- Don't wait for it: Rex gives loading the config only a short deadline.
    rex.exec.start({ bin, "start" }, { detach = true, stdout = false, stderr = false, env = env })
  end
end

-- Settings: install.lua, then settings.lua on top. A missing file is fine;
-- a broken one is an error, so a typo never silently drops a setting.
local function load_settings()
  local dir = (os.getenv("XDG_CONFIG_HOME") or (os.getenv("HOME") .. "/.config")) .. "/tinyarms/"
  local opts = {}
  for _, name in ipairs({ "install.lua", "settings.lua" }) do
    local f = io.open(dir .. name, "r")
    if f then
      f:close()
      local chunk, err = loadfile(dir .. name)   -- Rex runs Lua 5.1
      if not chunk then error("tinyarms: " .. err, 0) end
      local t = chunk()
      if type(t) ~= "table" then error("tinyarms: " .. dir .. name .. " must return a table", 0) end
      for k, v in pairs(t) do opts[k] = v end
    end
  end
  return opts
end

setup(load_settings())
