package tools

// RegisterAllTools registers all available tools to a registry
func RegisterAllTools(registry *Registry) {
	// Register core builtin tools
	RegisterBuiltinTools(registry)

	// Register advanced tools
	registry.Register(RipGrepTool())
	registry.Register(GlobTool())
	registry.Register(SmartEditTool())
	registry.Register(ReadManyFilesTool())
}
