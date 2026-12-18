package troth.jetbrains.protocol

/**
 * The little Markdown Troth's hover uses (bold, code, paragraphs, hard line
 * breaks) as HTML for the documentation popup. Everything else is escaped.
 */
object Markdown {
    fun toHtml(md: String): String {
        val paragraphs = md.replace("\r\n", "\n").split(Regex("\n{2,}")).filter { it.isNotBlank() }
        return paragraphs.joinToString("") { p ->
            val lines = p.split("\n")
            "<p>" + lines.mapIndexed { i, line ->
                val hard = line.endsWith("  ") && i < lines.size - 1
                inline(line.trimEnd()) + if (i < lines.size - 1) (if (hard) "<br>" else " ") else ""
            }.joinToString("") + "</p>"
        }
    }

    private fun inline(s: String): String {
        val out = StringBuilder()
        var i = 0
        while (i < s.length) {
            when {
                s.startsWith("**", i) && s.indexOf("**", i + 2) > i + 2 -> {
                    val end = s.indexOf("**", i + 2)
                    out.append("<b>").append(escape(s.substring(i + 2, end))).append("</b>")
                    i = end + 2
                }
                s[i] == '`' && s.indexOf('`', i + 1) > i -> {
                    val end = s.indexOf('`', i + 1)
                    out.append("<code>").append(escape(s.substring(i + 1, end))).append("</code>")
                    i = end + 1
                }
                else -> {
                    out.append(escape(s[i].toString()))
                    i++
                }
            }
        }
        return out.toString()
    }

    fun escape(s: String): String = s.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("\"", "&quot;")

    /** Hover contents in any of LSP's shapes, as Markdown or plain text. */
    fun hoverText(v: Any?): Pair<String, Boolean>? {
        val h = v.obj() ?: return null
        return when (val c = h["contents"]) {
            is String -> c to true
            is Map<*, *> -> {
                val m = c.obj()
                val value = m.str("value") ?: return null
                value to (m.str("kind") != "plaintext")
            }
            is List<*> -> c.mapNotNull { (it as? String) ?: it.obj().str("value") }.joinToString("\n\n") to true
            else -> null
        }?.takeIf { it.first.isNotBlank() }
    }
}
