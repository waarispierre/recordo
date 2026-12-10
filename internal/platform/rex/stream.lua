-- Streams a Rex terminal block's live screen as JSON lines, one per change.
--
-- Run by recordo as `rex do -s BLOCK - block=BLOCK ms=N`. Each tick reads the block's
-- size and its screen as escape sequences (the same snapshot `rex capture --format=vt`
-- prints) and writes a line only when either changed, so an idle terminal costs almost
-- nothing to record. The script runs until recordo kills it, or ends with an error when
-- the block goes away.
local blk = rex.block(rex.args.block)
local interval = (rex.args.ms or 33) / 1000
local args = {
  format = "vt",
  extra_cursor = true,
  extra_modes = true,
  extra_palette = true,
  area = { from = { tag = "active", x = 0, y = 0 } },
}
-- programStatus is the app and state a program in the terminal reports (OSC 7501),
-- such as Claude Code working; Rex shows it as the pane header's icon. Empty when none
-- has, or on a server too old to say.
local function programStatus()
  local ok, ps = pcall(function() return blk:call("program_status") end)
  local rec = ok and ps and ps.records and ps.records[1]
  if not rec then
    return "", ""
  end
  return rec.effective_app or rec.app or "", rec.state or ""
end

local prev, prevCols, prevRows, prevTitle, prevApp, prevState
while true do
  local size = blk:call("size")
  local r = blk:call("format", args)
  local title = blk:call("title").title or ""
  local app, state = programStatus()
  local statusChanged = app ~= prevApp or state ~= prevState
  if r.content ~= prev or size.columns ~= prevCols or size.rows ~= prevRows or title ~= prevTitle
      or statusChanged then
    local line = { cols = size.columns, rows = size.rows, vt = r.content }
    -- The pane header shows the title and status; send them only when they change.
    if title ~= prevTitle then
      line.title = title
    end
    if statusChanged then
      line.status = { app = app, state = state }
    end
    prev, prevCols, prevRows, prevTitle = r.content, size.columns, size.rows, title
    prevApp, prevState = app, state
    io.write(rex.json.encode(line), "\n")
  end
  rex.sleep(interval)
end
