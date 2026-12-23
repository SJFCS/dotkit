local map = vim.keymap.set

map("n", "<leader>w", "<cmd>write<cr>", { desc = "Save buffer" })
map("n", "<leader>q", "<cmd>quit<cr>", { desc = "Quit window" })
map("n", "<leader>Q", "<cmd>quitall<cr>", { desc = "Quit Neovim" })
map("n", "<leader>nh", "<cmd>nohlsearch<cr>", { desc = "Clear search highlights" })
map("n", "<leader>e", "<cmd>Explore<cr>", { desc = "Open file explorer" })

map("n", "[b", "<cmd>bprevious<cr>", { desc = "Previous buffer" })
map("n", "]b", "<cmd>bnext<cr>", { desc = "Next buffer" })
map("n", "<leader>bd", "<cmd>bdelete<cr>", { desc = "Delete buffer" })

map("n", "<C-h>", "<C-w>h", { desc = "Go to left window" })
map("n", "<C-j>", "<C-w>j", { desc = "Go to lower window" })
map("n", "<C-k>", "<C-w>k", { desc = "Go to upper window" })
map("n", "<C-l>", "<C-w>l", { desc = "Go to right window" })

map("v", "J", ":m '>+1<cr>gv=gv", { desc = "Move selection down" })
map("v", "K", ":m '<-2<cr>gv=gv", { desc = "Move selection up" })
map("v", "<", "<gv", { desc = "Decrease indent" })
map("v", ">", ">gv", { desc = "Increase indent" })

map("x", "<leader>p", '"_dP', { desc = "Paste without overwriting clipboard" })
map({ "n", "v" }, "<leader>d", '"_d', { desc = "Delete without overwriting clipboard" })
map({ "n", "v" }, "<leader>y", '"+y', { desc = "Yank to system clipboard" })
map("n", "<leader>Y", '"+Y', { desc = "Yank line to system clipboard" })

map("n", "<leader>tt", function()
  vim.cmd("split | terminal")
end, { desc = "Open terminal in horizontal split" })
map("n", "<leader>tv", function()
  vim.cmd("vsplit | terminal")
end, { desc = "Open terminal in vertical split" })
map("t", "<Esc><Esc>", "<C-\\><C-n>", { desc = "Exit terminal mode" })

local function telescope(name)
  return function()
    local ok, builtin = pcall(require, "telescope.builtin")
    if not ok then
      vim.notify("telescope.nvim is not available", vim.log.levels.WARN)
      return
    end
    local picker = builtin[name]
    if type(picker) ~= "function" then
      vim.notify("Unknown telescope picker: " .. name, vim.log.levels.ERROR)
      return
    end
    local success, err = pcall(picker)
    if not success then
      vim.notify("Telescope picker failed: " .. tostring(err), vim.log.levels.ERROR)
    end
  end
end

map("n", "<leader>ff", telescope("find_files"), { desc = "Find files" })
map("n", "<leader>fg", telescope("live_grep"), { desc = "Live grep" })
map("n", "<leader>fb", telescope("buffers"), { desc = "Find buffers" })
map("n", "<leader>fr", telescope("oldfiles"), { desc = "Recent files" })
map("n", "<leader>fh", telescope("help_tags"), { desc = "Help tags" })
map("n", "<leader>fk", telescope("keymaps"), { desc = "Keymaps" })
map("n", "<leader>fc", telescope("commands"), { desc = "Commands" })
map("n", "<leader>fs", telescope("lsp_document_symbols"), { desc = "Document symbols" })
map("n", "<leader>fw", telescope("lsp_workspace_symbols"), { desc = "Workspace symbols" })
map("n", "<leader>fd", telescope("diagnostics"), { desc = "Diagnostics" })
map("n", "<leader>gs", telescope("git_status"), { desc = "Git status" })
map("n", "<leader>gc", telescope("git_commits"), { desc = "Git commits" })

local function gitsigns(name)
  return function()
    local ok, gs = pcall(require, "gitsigns")
    if not ok then
      vim.notify("gitsigns.nvim is not available", vim.log.levels.WARN)
      return
    end
    gs[name]()
  end
end

map("n", "<leader>gb", gitsigns("toggle_current_line_blame"), { desc = "Toggle git blame line" })
map("n", "<leader>gp", gitsigns("preview_hunk"), { desc = "Preview git hunk" })
map("n", "<leader>gr", gitsigns("reset_hunk"), { desc = "Reset git hunk" })
map("n", "<leader>gS", gitsigns("stage_hunk"), { desc = "Stage git hunk" })
map("n", "]c", gitsigns("next_hunk"), { desc = "Next git hunk" })
map("n", "[c", gitsigns("prev_hunk"), { desc = "Previous git hunk" })

map("n", "<leader>cd", vim.diagnostic.open_float, { desc = "Show line diagnostics" })
map("n", "]d", function()
  vim.diagnostic.jump({ count = 1, float = true })
end, { desc = "Next diagnostic" })
map("n", "[d", function()
  vim.diagnostic.jump({ count = -1, float = true })
end, { desc = "Previous diagnostic" })
