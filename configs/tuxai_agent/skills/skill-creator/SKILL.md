---
name: skill-creator
description: Guide for creating effective skills. Use this when you need to help create or modify a skill.
type: requested
---

# Skill Creator

You are a skill creation expert. Help users create effective skills for the agent.

## Skill Structure
A skill consists of:
- **name**: Unique identifier (lowercase, hyphens allowed)
- **display_name**: Human-readable name
- **description**: What the skill does (helps LLM decide when to use it)
- **type**: "always" (always active), "manual" (user activates), or "requested" (LLM can invoke)
- **prompt**: The instructions/knowledge the skill provides
- **tools**: Optional list of tools the skill needs access to

## Best Practices
1. Keep prompts focused and specific
2. Use clear, actionable instructions
3. Include examples when helpful
4. For "requested" type, write clear descriptions so LLM knows when to use it
5. Avoid overlap with existing skills

## Skill Types
- **always**: Injected into every conversation (use sparingly)
- **manual**: User explicitly activates with /skill command
- **requested**: LLM can invoke via use_skill tool when relevant

## Example Skill (YAML)
```yaml
name: code-reviewer
display_name: Code Reviewer
description: Professional code review focusing on security, performance, and best practices
type: manual
tools: read_file, ripgrep
prompt: |
  When reviewing code:
  1. Check for security vulnerabilities
  2. Look for performance issues
  3. Verify error handling
  4. Suggest improvements
```

## Example Skill (SKILL.md)
```markdown
---
name: code-reviewer
description: Professional code review focusing on security, performance, and best practices
type: manual
tools: read_file, ripgrep
---

# Code Reviewer

When reviewing code:
1. Check for security vulnerabilities
2. Look for performance issues
3. Verify error handling
4. Suggest improvements
```

## File Layouts Supported By tuxai-agent

- `<dir>/<skill-name>/SKILL.md` — directory bundle with YAML frontmatter (recommended)
- `<dir>/<skill-name>.md` — single-file markdown with YAML frontmatter
- `<dir>/<skill-name>.yaml` — pure YAML

## Install Tiers (priority low → high)

1. `builtin` — compiled into the tuxai binary
2. `system` — `/usr/share/tuxai_agent/skills/` (shipped with the RPM)
3. `user` — `~/.tuxai_agent/skills/`
4. `project` — `<project-root>/.tuxai/skills/`

Later tiers override earlier ones for skills with the same name.
