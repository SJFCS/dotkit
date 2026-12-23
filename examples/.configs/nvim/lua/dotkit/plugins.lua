local plugin_specs = {
  "https://github.com/folke/tokyonight.nvim",
  "https://github.com/nvim-lua/plenary.nvim",
  "https://github.com/nvim-telescope/telescope.nvim",
  "https://github.com/nvim-lualine/lualine.nvim",
  "https://github.com/lewis6991/gitsigns.nvim",
  "https://github.com/folke/which-key.nvim",
}

if vim.pack then
  local ok, err = pcall(vim.pack.add, plugin_specs, { confirm = false })
  if not ok then
    vim.notify("dotkit.nvim: plugin installation failed: " .. tostring(err), vim.log.levels.WARN)
  end
else
  vim.notify("dotkit.nvim: Neovim 0.12+ is required for automatic plugin management", vim.log.levels.WARN)
end

local function try_setup(name, callback)
  local ok, err = pcall(callback)
  if not ok then
    vim.notify(("dotkit.nvim: %s setup failed: %s"):format(name, tostring(err)), vim.log.levels.WARN)
  end
end

try_setup("tokyonight.nvim", function()
  require("tokyonight").setup({
    style = "night",
    transparent = false,
    terminal_colors = true,
    styles = {
      comments = { italic = true },
      keywords = { italic = true },
      sidebars = "dark",
      floats = "dark",
    },
  })
  vim.cmd("colorscheme tokyonight-night")
end)

if vim.g.colors_name == nil then
  pcall(vim.cmd, "colorscheme habamax")
end

try_setup("lualine.nvim", function()
  require("lualine").setup({
    options = {
      theme = "auto",
      globalstatus = true,
      component_separators = { left = "│", right = "│" },
      section_separators = { left = "", right = "" },
      disabled_filetypes = { statusline = { "lazy", "mason", "NvimTree" } },
    },
    sections = {
      lualine_a = { "mode" },
      lualine_b = { "branch", "diff", "diagnostics" },
      lualine_c = { { "filename", path = 1 } },
      lualine_x = { "encoding", "fileformat", "filetype" },
      lualine_y = { "progress" },
      lualine_z = { "location" },
    },
  })
end)

try_setup("gitsigns.nvim", function()
  require("gitsigns").setup({
    current_line_blame = false,
    preview_config = { border = "rounded" },
  })
end)

try_setup("which-key.nvim", function()
  local wk = require("which-key")
  wk.setup({
    preset = "classic",
    delay = 400,
  })
  wk.add({
    { "<leader>b", group = "Buffers" },
    { "<leader>c", group = "Code" },
    { "<leader>f", group = "Find" },
    { "<leader>g", group = "Git" },
    { "<leader>t", group = "Terminal" },
  })
end)

try_setup("telescope.nvim", function()
  require("telescope").setup({
    defaults = {
      sorting_strategy = "ascending",
      layout_strategy = "horizontal",
      layout_config = {
        prompt_position = "top",
      },
      path_display = { "smart" },
    },
    pickers = {
      find_files = { hidden = true },
    },
  })
end)
