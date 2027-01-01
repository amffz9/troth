package troth.jetbrains.protocol

/** Plain-text views of `troth/explainTarget` and `troth/previewStatement` answers. */
object Explain {
    fun target(v: Any?): String {
        val m = v.obj() ?: return "Troth sent no explanation."
        val status = TrothStatus.fromJson(m)
        val out = StringBuilder()
        val where = listOfNotNull(m.str("file")?.takeIf { it.isNotBlank() }, m.str("rootLabel")?.let { "in $it" }).joinToString(" ")
        if (where.isNotBlank()) out.append(where).append('\n')
        out.append(StatusText.widget(status)).append(" — ").append(StatusText.advice(status)).append('\n')
        status?.reason?.takeIf { it.isNotBlank() && status.state != "bound" }?.let { out.append("Reason: ").append(it).append('\n') }
        status?.dialect?.let { out.append("SQL dialect: ").append(it.name).append(", chosen for ").append(it.from).append('\n') }
        if (status?.state == "not-running") out.append("Colours, keywords and functions work without Troth. Start it to see the database, the rules that match and the names.\n")
        status?.target?.let { t ->
            out.append("Target: ").append(listOfNotNull(t.connection, t.databaseName ?: t.database).joinToString(" / "))
            if (t.readOnly) out.append(" (read-only)")
            if (t.also.isNotEmpty()) out.append(", also ").append(t.also.joinToString(", "))
            out.append('\n')
        }
        status?.freshness?.let { out.append("Catalog: ").append(it).append('\n') }
        status?.notes?.forEach { out.append("  ").append(it).append('\n') }
        val candidates = m["candidates"].list().mapNotNull { it.obj() }
        if (candidates.isNotEmpty()) {
            out.append("\nWhat matched:\n")
            for (c in candidates) {
                out.append(if (c.bool("won")) "  → " else "    ")
                val what = when {
                    c.str("pattern") != null -> c.str("pattern")
                    else -> c.str("source")
                }
                out.append(what)
                c.str("alias")?.let { out.append("  →  ").append(it) }
                c.child("target")?.let { t -> out.append("  →  ").append(listOfNotNull(t.str("connection"), t.str("databaseName") ?: t.str("database")).joinToString(" / ")) }
                c.int("line")?.takeIf { it > 0 }?.let { out.append("  (line ").append(it).append(')') }
                c.str("reason")?.takeIf { it.isNotBlank() }?.let { out.append("  ").append(it) }
                out.append('\n')
            }
        }
        m.child("rules")?.let { r ->
            out.append("\nRule file .troth/scope.toml: ")
            out.append(
                when {
                    r.bool("missing") -> "none"
                    r.str("problem") != null -> "problem: " + r.str("problem")
                    r.bool("reviewed") -> "reviewed in Troth"
                    else -> "changed, not yet reviewed in Troth"
                },
            ).append('\n')
            val aliases = r["aliases"].list().mapNotNull { it as? String }
            val paths = r["paths"].list().mapNotNull { it as? String }
            if (aliases.isNotEmpty()) out.append("  Aliases changed: ").append(aliases.joinToString(", ")).append('\n')
            if (paths.isNotEmpty()) out.append("  Paths changed: ").append(paths.joinToString(", ")).append('\n')
        }
        return out.toString().trimEnd()
    }

    fun preview(v: Any?): String {
        val m = v.obj() ?: return "Troth sent no preview."
        val out = StringBuilder()
        out.append(m.str("text") ?: "").append("\n\n")
        TrothStatus.Target.fromJson(m["target"])?.let { t ->
            out.append("Database: ").append(listOfNotNull(t.connection, t.databaseName ?: t.database).joinToString(" / "))
            if (t.readOnly) out.append(" (read-only)")
            out.append('\n')
        }
        m.str("rule")?.takeIf { it.isNotBlank() }?.let { out.append("Rule: ").append(it).append('\n') }
        out.append(if (m.bool("complete")) "The statement is complete." else "The statement is not complete.").append('\n')
        for (r in m["reasons"].list().mapNotNull { it as? String }) out.append("• ").append(r).append('\n')
        out.append(if (m.bool("shown")) "Shown in Troth's window. Nothing was run." else "Troth's window did not take it; is Troth open? Nothing was run.")
        return out.toString().trimEnd()
    }
}
