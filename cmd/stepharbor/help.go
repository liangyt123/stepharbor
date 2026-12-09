package main

// Central help routing keeps inspection available without opening a project,
// invoking an external tool or resolving a model. Reuse the existing usages.
func commandHelp(args []string) (string, bool) {
	var topic string
	switch {
	case len(args) >= 2 && len(args) <= 3 && args[0] == "help":
		topic = args[1]
	case len(args) >= 2 && len(args) <= 3 && (args[len(args)-1] == "--help" || args[len(args)-1] == "-h"):
		topic = args[0]
	default:
		return "", false
	}
	switch topic {
	case "contribute", "harvest":
		return contributionUsage, true
	case "check", "hooks", "ci":
		return qualityUsage + "\nExample: stepharbor hooks install; stepharbor ci init --ref FULL_COMMIT_SHA\nHooks and workflow creation are explicit; existing custom files are preserved.", true
	case "env", "doctor":
		return environmentUsage, true
	case "outdated", "update":
		return updateUsage, true
	case "sync":
		return syncUsage, true
	case "init":
		return "Usage: stepharbor init [--json]\nInstall guidance from the pinned Go dependency; preserve existing team rules.\nThen run doctor, hooks install and ci init --ref FULL_COMMIT_SHA as applicable.", true
	case "search":
		return "Usage: stepharbor search QUERY\nSearch downloaded pinned capability catalogs; output JSON. Example: stepharbor search 'docker executor'", true
	case "audit":
		if args[0] == "help" {
			return "Usage: stepharbor audit [architecture-audit flags]\nExample: stepharbor audit -output architecture-report\nRun the pinned architecture audit. Its -help flag lists all audit options. Keep reports local.", true
		}
	case "version":
		return "Usage: stepharbor version\nShow the installed CLI build version (not necessarily the project's module version).", true
	case "serve":
		if args[0] == "help" {
			return "Usage: stepharbor serve [--listen IP:PORT] [--db PATH]\nRequires a build with SQLite service enabled, a loopback endpoint and STEPHARBOR_TOKEN (32-512 bytes).", true
		}
	case "call":
		return "Usage: stepharbor call [FILE|-]\nRead a bounded JSON request from a file or stdin. Send to STEPHARBOR_URL (default http://127.0.0.1:8787) with STEPHARBOR_TOKEN.", true
	}
	return "", false
}
