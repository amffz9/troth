package troth.jetbrains.protocol

/** The answer to `troth/status`, plus the states only the plugin knows. */
data class TrothStatus(
    val state: String,
    val reason: String = "",
    val action: String = "none",
    val root: String? = null,
    val rootLabel: String? = null,
    val file: String? = null,
    val language: String? = null,
    val target: Target? = null,
    val freshness: String? = null,
    val notes: List<String> = emptyList(),
    val request: String? = null,
    /** What the user chose for a file that has no database. */
    val dialect: Dialect? = null,
) {
    /** A dialect, and where it was chosen: "this file" or "the folder reports". */
    data class Dialect(val name: String, val from: String)

    data class Target(
        val profile: String,
        val database: String,
        val connection: String?,
        val databaseName: String?,
        val readOnly: Boolean,
        val also: List<String>,
    ) {
        companion object {
            fun fromJson(v: Any?): Target? {
                val m = v.obj() ?: return null
                return Target(
                    profile = m.str("profile") ?: "",
                    database = m.str("database") ?: "",
                    connection = m.str("connection"),
                    databaseName = m.str("databaseName"),
                    readOnly = m.bool("readOnly"),
                    also = m["also"].list().mapNotNull { it as? String },
                )
            }
        }
    }

    companion object {
        // Plugin-side states, never sent by Troth.
        const val NOT_FOUND = "not-found" // the program is not installed or configured
        const val STARTING = "starting"
        const val DISCONNECTED = "disconnected" // the user disconnected this project
        const val STOPPED = "stopped" // the proxy ended and is not restarted
        const val NO_FILE = "no-file" // no editor, or a file Troth does not read

        fun fromJson(v: Any?): TrothStatus? {
            val m = v.obj() ?: return null
            val catalog = m.child("catalog")
            return TrothStatus(
                state = m.str("state") ?: return null,
                reason = m.str("reason") ?: "",
                action = m.str("action") ?: "none",
                root = m.str("root"),
                rootLabel = m.str("rootLabel"),
                file = m.str("file"),
                language = m.str("language"),
                target = Target.fromJson(m["target"]),
                freshness = catalog.str("freshness"),
                notes = catalog?.get("notes").list().mapNotNull { it as? String },
                request = m.str("request"),
                dialect = m.child("dialect")?.let { Dialect(it.str("name") ?: return@let null, it.str("from") ?: "") },
            )
        }

        fun local(state: String, reason: String) = TrothStatus(state = state, reason = reason)
    }
}

/** The words the status bar and the popup use for each state (README "What the editor does per state"). */
object StatusText {
    /** The status bar text, without the drop-down mark. */
    fun widget(s: TrothStatus?): String {
        if (s == null) return "Troth"
        val word = if (s.state == "bound") withFreshness(databaseName(s.target) ?: "bound", s.freshness) else stateWord(s.state)
        return listOfNotNull("Troth", word, s.dialect?.name).joinToString(" · ")
    }

    /** What the tool window says beside a folder: the words of the status bar, with the connection before the database. */
    fun folder(s: TrothStatus): String =
        if (s.state == "bound") withFreshness(connectionAndDatabase(s.target), s.freshness) else stateWord(s.state).orEmpty()

    private fun databaseName(t: TrothStatus.Target?): String? = t?.databaseName?.takeIf { it.isNotBlank() } ?: t?.database

    private fun connectionAndDatabase(t: TrothStatus.Target?): String =
        listOfNotNull(t?.connection?.takeIf { it.isNotBlank() }, databaseName(t)).joinToString(" / ")

    private fun withFreshness(name: String, freshness: String?): String = when (freshness) {
        null, "", "current" -> name
        "not-read" -> "$name (not read)"
        else -> "$name ($freshness)"
    }

    /** The word for a state without a database, or null where there is nothing to say. */
    private fun stateWord(state: String): String? = when (state) {
        "not-running" -> "not running"
        "unsupported", "no-root", TrothStatus.NO_FILE -> null
        "unmapped" -> "connect workspace"
        "unbound", "no-target" -> "not connected"
        "pending" -> "approve in Troth"
        "rules-unknown" -> "reading rules"
        "rules-invalid" -> "rule file problem"
        "suspended" -> "review rules"
        "unbound-alias" -> "alias needs a target"
        "unavailable" -> "unavailable"
        "restart-needed" -> "restart needed"
        TrothStatus.NOT_FOUND -> "not installed"
        TrothStatus.STARTING -> "starting"
        TrothStatus.DISCONNECTED -> "disconnected"
        TrothStatus.STOPPED -> "stopped"
        else -> state
    }

    private val nothingSetUp = setOf("unbound", "no-target", "not-running", "unsupported", "no-root", "unmapped",
        TrothStatus.STARTING, TrothStatus.NOT_FOUND, TrothStatus.STOPPED, TrothStatus.DISCONNECTED)

    /**
     * Whether the status bar stays empty: most program files have no SQL, so
     * one in a folder that is not connected says nothing about it.
     */
    fun isQuiet(isCode: Boolean, s: TrothStatus): Boolean = isCode && s.state in nothingSetUp

    /** The tooltip: what the user can do, and how Troth reads the SQL when that was chosen. */
    fun tooltip(s: TrothStatus): String {
        val dialect = s.dialect ?: return advice(s)
        return "${advice(s)} Troth reads its SQL as ${dialect.name}, chosen for ${dialect.from}; the IDE's own SQL dialect is a separate setting."
    }

    /** One sentence saying what the user can do, shown first in the popup. */
    fun advice(s: TrothStatus?): String {
        if (s == null) return "Open a file with SQL in it."
        return when (s.state) {
            "bound" -> {
                val t = s.target
                buildString {
                    append("Names come from ")
                    append(connectionAndDatabase(t))
                    if (t?.readOnly == true) append(", read-only")
                    append('.')
                    when (s.freshness) {
                        "stale" -> append(" The names may have changed since Troth read them.")
                        "partial" -> append(" The login may not see everything.")
                        "not-read" -> append(" Troth has not read the names yet.")
                    }
                }
            }
            "not-running" -> "Troth is not running. Start Troth; suggestions follow when it runs."
            "unsupported", "no-root", TrothStatus.NO_FILE -> s.reason.ifBlank { "Troth reads SQL files and SQL in PHP strings only." }
            "unmapped" -> "Troth cannot place this folder: ${s.reason}".trimEnd(':', ' ')
            "unbound", "no-target" -> "This folder is not connected to a database. Choose Connect Folder, then approve it in Troth."
            "pending" -> "Approve this folder in Troth."
            "rules-unknown" -> "Sending the rule file to Troth."
            "rules-invalid" -> "The rule file .troth/scope.toml has a problem: ${s.reason}"
            "suspended" -> "The rule file changed; review it in Troth."
            "unbound-alias" -> "The rule's alias needs a target in Troth."
            "unavailable" -> s.reason.ifBlank { "The database is not available; open Troth." }
            "restart-needed" -> "Troth is running now. Restart the Troth connection to get suggestions."
            TrothStatus.NOT_FOUND -> s.reason
            TrothStatus.STARTING -> "Starting Troth's editor link."
            TrothStatus.DISCONNECTED -> "This project is disconnected from Troth. Connect it again to get names."
            TrothStatus.STOPPED -> s.reason.ifBlank { "The Troth editor link stopped." }
            else -> s.reason
        }
    }
}
