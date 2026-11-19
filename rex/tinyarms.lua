-- tinyarms: Conductor-style git worktree workspaces for Rex.
--
-- In init.lua:
--
--   require("tinyarms").setup{}
--
-- Options, all optional:
--
--   bin          path to the tinyarms CLI (default ~/.local/bin/tinyarms)
--   rex          path to the rex CLI, for processes Rex starts without it on
--                their PATH (install.sh fills this in; tinyarms also looks for it)
--   home         where workspaces live (default $TINYARMS_HOME or ~/rex-workspaces)
--   keys         true for the default shortcuts, false for none, or a table
--                such as { new = "ctrl+cmd+n", jump = false } to change some
--   guard_close  true to make cmd+w and alt+cmd+w refuse to close a workspace
--                tab with unsaved work (default false; replaces Rex's own
--                bindings for those keys)
--   background   false to skip the background process that keeps tab labels
--                and closed tabs up to date (default true)
--
-- The logic lives in the tinyarms CLI. These actions open it in a floating popup.

local M = {}

local terminal = "com.superlogical.terminal"

local default_keys = {
  new = "ctrl+cmd+n",
  jump = "ctrl+cmd+g",   -- not ctrl+cmd+j: something outside Rex swallows that one
  archive = "ctrl+cmd+a",
  restore = "ctrl+cmd+r",
  add_repo = false,
}

function M.setup(opts)
  opts = opts or {}
  local home = os.getenv("HOME")
  local bin = opts.bin or (home .. "/.local/bin/tinyarms")
  local ws_home = opts.home or os.getenv("TINYARMS_HOME") or (home .. "/rex-workspaces")
  local env = { TINYARMS_HOME = ws_home, TINYARMS_REX = opts.rex }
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
            "TINYARMS_REX=" .. (opts.rex or ""),
            "WS_CWD=" .. cwd,
            "WS_SESSION=" .. (ctx.session_id or ""),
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
    description = "Create a git worktree off the latest origin/main and open Claude in it",
    category = "Workspaces",
    keywords = "worktree branch conductor",
    -- The popup records the tab it creates. The action returns at once
    -- because the app ignores the keyboard while an action runs; Go to New
    -- Workspace (ctrl+cmd+g) switches there.
    run = function(ctx) popup(ctx, "new", last_tab) end,
  }

  rex.action{
    name = "tinyarms_jump",
    title = "Go to New Workspace",
    description = "Switch to the workspace tab last created or restored",
    category = "Workspaces",
    keywords = "jump switch last new restored tab",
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
    category = "Workspaces",
    keywords = "worktree close conductor",
    run = function(ctx) popup(ctx, "archive") end,
  }

  rex.action{
    name = "tinyarms_restore",
    title = "Restore Workspace",
    description = "Bring back an archived workspace and resume its Claude conversation",
    category = "Workspaces",
    keywords = "worktree reopen conductor history",
    run = function(ctx) popup(ctx, "restore", last_tab) end,
  }

  rex.action{
    name = "tinyarms_add_repo",
    title = "Add Repo to Workspaces",
    description = "Add a repo folder to the New Workspace picker",
    category = "Workspaces",
    keywords = "worktree onboard register folder conductor",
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
  -- opens the Archive prompt instead. Anything else closes as usual. Closes
  -- that skip these keys, like the tab's close button, can't be intercepted;
  -- tinyarms handles them afterwards.
  if opts.guard_close then
    local function window_of(view, block_id)
      for _, w in ipairs(view.windows or {}) do
        local n, found = 0, false
        for _, layer in ipairs(w.layers or {}) do
          for _, b in ipairs(layer.blocks or {}) do
            n = n + 1
            if b.block_id == block_id then found = true end
          end
        end
        if found then return w, n end
      end
    end

    rex.action{
      name = "tinyarms_guard_close",
      title = "Close (Checking Workspaces)",
      description = "Close, but refuse to close a workspace tab that has unsaved work",
      category = "Workspaces",
      args = { action = "string?" },
      run = function(ctx, args)
        local action = args.action or "client.close"
        local view = rex.session.view{}
        local w, blocks = nil, 0
        if view and ctx.block_id then w, blocks = window_of(view, ctx.block_id) end
        local closes_tab = action == "client.tab.close" or blocks <= 1
        if w and closes_tab then
          local r = rex.exec({ bin, "check-close", w.window_id }, { timeout = 10, env = env })
          if r and r.code == 3 then
            popup(ctx, "close-guard")
            return
          end
        end
        rex.client.queue(action)
      end,
    }

    rex.bind("cmd+w", "tinyarms_guard_close", { action = "client.close" })
    rex.bind("alt+cmd+w", "tinyarms_guard_close", { action = "client.tab.close" })
  end

  -- Background: tab labels with PR state, and handling of tabs closed outside
  -- Archive. Both exit at once if a copy is already running, so reloading the
  -- config is safe.
  if opts.background ~= false then
    -- tinyarms start detaches them from Rex, which can kill processes it started.
    -- Don't wait for it: Rex gives loading the config only a short deadline.
    rex.exec.start({ bin, "start" }, { detach = true, stdout = false, stderr = false, env = env })
  end
end

return M
