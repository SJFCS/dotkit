vim.diagnostic.config({
  virtual_text = {
    spacing = 4,
    source = "if_many",
  },
  severity_sort = true,
  underline = true,
  update_in_insert = false,
  float = {
    border = "rounded",
    source = true,
  },
  signs = {
    text = {
      [vim.diagnostic.severity.ERROR] = "E",
      [vim.diagnostic.severity.WARN] = "W",
      [vim.diagnostic.severity.INFO] = "I",
      [vim.diagnostic.severity.HINT] = "H",
    },
  },
})

local servers = {
  lua_ls = {
    cmd = { "lua-language-server" },
    filetypes = { "lua" },
    root_markers = { ".luarc.json", ".luarc.jsonc", ".stylua.toml", "stylua.toml", ".git" },
    settings = {
      Lua = {
        runtime = { version = "LuaJIT" },
        diagnostics = { globals = { "vim" } },
        workspace = { checkThirdParty = false },
        telemetry = { enable = false },
      },
    },
  },
  rust_analyzer = {
    cmd = { "rust-analyzer" },
    filetypes = { "rust" },
    root_markers = { "Cargo.toml", ".git" },
  },
  gopls = {
    cmd = { "gopls" },
    filetypes = { "go", "gomod", "gowork", "gotmpl" },
    root_markers = { "go.work", "go.mod", ".git" },
  },
  pyright = {
    cmd = { "pyright-langserver", "--stdio" },
    filetypes = { "python" },
    root_markers = { "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", ".git" },
  },
  clangd = {
    cmd = { "clangd", "--background-index" },
    filetypes = { "c", "cpp", "objc", "objcpp" },
    root_markers = { "compile_commands.json", "compile_flags.txt", ".clangd", ".git" },
  },
}

if vim.lsp.config and vim.lsp.enable then
  for name, config in pairs(servers) do
    if vim.fn.executable(config.cmd[1]) == 1 then
      vim.lsp.config(name, config)
      vim.lsp.enable(name)
    end
  end
else
  vim.notify("dotkit.nvim: Neovim 0.11+ is required for built-in LSP setup", vim.log.levels.WARN)
end

local attach_group = vim.api.nvim_create_augroup("dotkit-lsp-attach", { clear = true })

vim.api.nvim_create_autocmd("LspAttach", {
  group = attach_group,
  desc = "Configure LSP mappings, highlights, and completion",
  callback = function(event)
    local bufnr = event.buf
    local client = vim.lsp.get_client_by_id(event.data.client_id)
    if not client then
      return
    end

    local function map(lhs, rhs, desc)
      vim.keymap.set("n", lhs, rhs, { buffer = bufnr, desc = desc })
    end

    map("gd", vim.lsp.buf.definition, "Go to definition")
    map("gD", vim.lsp.buf.declaration, "Go to declaration")
    map("gO", vim.lsp.buf.document_symbol, "Document symbols")
    map("gra", vim.lsp.buf.code_action, "Code action")
    map("grn", vim.lsp.buf.rename, "Rename symbol")
    map("grr", vim.lsp.buf.references, "References")
    map("gri", vim.lsp.buf.implementation, "Implementations")
    map("grt", vim.lsp.buf.type_definition, "Type definition")
    map("K", vim.lsp.buf.hover, "Hover documentation")
    map("<leader>ca", vim.lsp.buf.code_action, "Code action")
    map("<leader>cr", vim.lsp.buf.rename, "Rename symbol")
    map("<leader>cf", function()
      vim.lsp.buf.format({ async = true, timeout_ms = 2000 })
    end, "Format buffer")

    if vim.lsp.completion and client:supports_method("textDocument/completion", bufnr) then
      vim.lsp.completion.enable(true, client.id, bufnr, { autotrigger = true })
    end

    if client:supports_method("textDocument/documentHighlight", bufnr) then
      local highlight_group = vim.api.nvim_create_augroup("dotkit-lsp-highlight-" .. bufnr, { clear = true })
      vim.api.nvim_create_autocmd({ "CursorHold", "CursorHoldI" }, {
        group = highlight_group,
        buffer = bufnr,
        callback = vim.lsp.buf.document_highlight,
      })
      vim.api.nvim_create_autocmd({ "CursorMoved", "CursorMovedI", "BufLeave" }, {
        group = highlight_group,
        buffer = bufnr,
        callback = vim.lsp.buf.clear_references,
      })
    end
  end,
})
