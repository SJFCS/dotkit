local opt = vim.opt

opt.number = true
opt.relativenumber = true
opt.numberwidth = 4
opt.signcolumn = "yes:1"
opt.cursorline = true
opt.cursorlineopt = "number,line"
opt.wrap = false
opt.linebreak = true
opt.scrolloff = 8
opt.sidescrolloff = 8
opt.colorcolumn = "100"

opt.tabstop = 4
opt.shiftwidth = 4
opt.softtabstop = 0
opt.expandtab = true
opt.smartindent = true
opt.autoindent = true
opt.list = true
opt.listchars = { tab = "» ", trail = "·", nbsp = "␣" }

opt.ignorecase = true
opt.smartcase = true
opt.incsearch = true
opt.hlsearch = true
opt.inccommand = "nosplit"

opt.mouse = "a"
opt.clipboard = "unnamedplus"
opt.hidden = true
opt.confirm = true
opt.autoread = true
opt.undofile = true
opt.backup = false
opt.writebackup = true
opt.swapfile = true
opt.updatetime = 250
opt.timeoutlen = 400
opt.ttimeoutlen = 10
opt.completeopt = { "menu", "menuone", "noselect" }
opt.pumheight = 12

opt.splitbelow = true
opt.splitright = true
opt.splitkeep = "screen"
opt.fillchars = { eob = " ", fold = "·", vert = "│", diff = "╱" }
opt.laststatus = 3
opt.showtabline = 2
opt.showmode = false
opt.termguicolors = true
opt.background = "dark"

opt.shortmess:append("Ic")
opt.jumpoptions = "view"
opt.virtualedit = "block"
opt.wildmode = { "longest", "list", "full" }
opt.wildignorecase = true
opt.diffopt:append("algorithm:histogram")
opt.formatoptions:remove({ "o", "r" })

if vim.fn.has("nvim-0.11") == 1 then
  opt.winborder = "rounded"
end
