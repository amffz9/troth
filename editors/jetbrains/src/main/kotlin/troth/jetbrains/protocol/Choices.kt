package troth.jetbrains.protocol

/** A file or folder as `troth/choices`, `troth/choose` and `troth/requestBinding` take it. */
data class PathParam(val uri: String, val folder: Boolean) {
    fun toJson(): Map<String, Any?> = linkedMapOf("uri" to uri, "folder" to folder)
}

/** The answer to `troth/choices`: the approved databases, and what the asked files and folders have now. */
data class Choices(val state: String, val reason: String, val action: String, val choices: List<Choice>, val paths: List<ChosenPath>) {
    /** One whole database approved for the project folder. */
    data class Choice(
        val id: String,
        val connection: String,
        val database: String,
        val also: List<String>,
        val readOnly: Boolean,
        val isDefault: Boolean,
        val aliases: List<String>,
        val problem: String,
    )

    /** What a file or folder has now: [own] is the id of its own choice; [without] what applies without that. */
    data class ChosenPath(
        val path: String,
        val folder: Boolean,
        val own: String?,
        val applies: String,
        val from: String,
        val without: String,
        val withoutFrom: String,
    )

    /** Whether every asked path has this database as its own choice. */
    fun isOwn(choice: Choice): Boolean = paths.isNotEmpty() && paths.all { it.own == choice.id }

    companion object {
        fun fromJson(v: Any?): Choices? {
            val m = v.obj() ?: return null
            return Choices(
                state = m.str("state") ?: return null,
                reason = m.str("reason") ?: "",
                action = m.str("action") ?: "none",
                choices = m["choices"].list().mapNotNull { choice(it.obj()) },
                paths = m["paths"].list().mapNotNull { path(it.obj()) },
            )
        }

        private fun choice(m: Map<String, Any?>?): Choice? = Choice(
            id = m.str("id") ?: return null,
            connection = m.str("connection") ?: "",
            database = m.str("database") ?: "",
            also = strings(m?.get("also")),
            readOnly = m.bool("readOnly"),
            isDefault = m.bool("default"),
            aliases = strings(m?.get("aliases")),
            problem = m.str("problem") ?: "",
        )

        private fun path(m: Map<String, Any?>?): ChosenPath? = ChosenPath(
            path = m.str("path") ?: return null,
            folder = m.bool("folder"),
            own = m.str("own"),
            applies = m.str("applies") ?: "",
            from = m.str("from") ?: "",
            without = m.str("without") ?: "",
            withoutFrom = m.str("withoutFrom") ?: "",
        )

        private fun strings(v: Any?): List<String> = v.list().mapNotNull { it as? String }
    }
}

/** The words of the Choose Database menu. */
object ChoicesText {
    /** "reports/", "reports/daily.sql" or "3 files and folders". */
    fun title(paths: List<Choices.ChosenPath>): String {
        val only = paths.singleOrNull() ?: return "${paths.size} files and folders"
        return when {
            only.path == "." -> "the whole folder"
            only.folder -> only.path + "/"
            else -> only.path
        }
    }

    /** What applies now, and where that comes from. */
    fun appliesNow(paths: List<Choices.ChosenPath>): String {
        val first = paths.firstOrNull() ?: return ""
        return when {
            paths.any { it.applies != first.applies || it.from != first.from } -> "They have different databases now"
            first.applies.isEmpty() -> first.from
            else -> "Now ${first.applies}, from ${first.from}"
        }
    }

    /** What the menu says beside a database. */
    fun facts(c: Choices.Choice): String = listOfNotNull(
        "also reads ${c.also.joinToString(", ")}".takeIf { c.also.isNotEmpty() },
        "default".takeIf { c.isDefault },
        "alias ${c.aliases.joinToString(", ")}".takeIf { c.aliases.isNotEmpty() },
        "read-only".takeIf { c.readOnly },
        c.problem.takeIf { it.isNotEmpty() },
    ).joinToString(" · ")

    /** Says what applies once the choices of [paths] are taken away, or null when there are none. */
    fun clear(paths: List<Choices.ChosenPath>): String? {
        val chosen = paths.filter { it.own != null }
        val first = chosen.firstOrNull() ?: return null
        return when {
            chosen.any { it.without != first.without } -> "Clear Choice"
            first.without.isEmpty() -> "Clear Choice (then no names)"
            else -> "Clear Choice (then ${first.without})"
        }
    }
}
