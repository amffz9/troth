package troth.jetbrains.toolwindow

import troth.jetbrains.protocol.StatusText
import troth.jetbrains.protocol.TrothStatus
import troth.jetbrains.protocol.WorkspaceFolder

/** What Enter or a double-click on a row does: the most useful thing for its state. */
enum class RowStep { CHOOSE_DATABASE, CONNECT_FOLDER, EXPLAIN_TARGET, OPEN_IN_TROTH, RESTART_CONNECTION, RECONNECT_PROJECT, OPEN_SETTINGS, NOTHING }

/** One row of the tool window: a project folder, its database or what is missing, and what to do about it. */
data class FolderRow(val folder: WorkspaceFolder, val state: String, val advice: String, val step: RowStep) {
    companion object {
        const val NO_FILE_OPEN = "open a SQL file to see its database"

        /**
         * The row of [folder]. [project] is the state of the project's link,
         * null while nothing has asked for one; [own] is what Troth says of
         * the folder as a whole, null when it does not; [openFiles] is what
         * it says of the files open in it.
         */
        fun of(folder: WorkspaceFolder, project: TrothStatus?, own: TrothStatus?, openFiles: List<TrothStatus>): FolderRow = when {
            project != null && project.state != "running" ->
                FolderRow(folder, StatusText.folder(project), StatusText.advice(project), stepFor(project.state))
            own != null -> ofWholeFolder(folder, own, openFiles)
            else -> ofOpenFiles(folder, openFiles)
        }

        /** The folder's own database, and those of open files only where they have another. */
        private fun ofWholeFolder(folder: WorkspaceFolder, own: TrothStatus, openFiles: List<TrothStatus>): FolderRow {
            val ownState = StatusText.folder(own)
            val others = withoutThoseSayingNothing(openFiles).filter { it.state != TrothStatus.STARTING && StatusText.folder(it) != ownState }
            val step = if (own.state in REVIEWED_IN_TROTH) RowStep.OPEN_IN_TROTH else stepFor(own.state)
            if (others.isEmpty()) return FolderRow(folder, ownState, StatusText.advice(own), step)
            return FolderRow(
                folder,
                state = ownState + ", open files: " + allDifferent(others, StatusText::folder).joinToString(", "),
                advice = StatusText.advice(own) + " Files open in this folder have another state or database: " + allDifferent(others, StatusText::advice).joinToString(" "),
                step = step,
            )
        }

        /** With a Troth that knows only the databases of files: what the files open in the folder have. */
        private fun ofOpenFiles(folder: WorkspaceFolder, openFiles: List<TrothStatus>): FolderRow {
            val statuses = withoutThoseSayingNothing(openFiles)
            if (statuses.isEmpty()) {
                return FolderRow(folder, NO_FILE_OPEN, "Troth tells the database of a file once it is open. You can choose one for the folder now.", RowStep.CHOOSE_DATABASE)
            }
            return FolderRow(
                folder,
                state = allDifferent(statuses, StatusText::folder).joinToString(", "),
                advice = allDifferent(statuses, StatusText::advice).joinToString(" ") + " This is what the files open in this folder have.",
                step = statuses.map { stepFor(it.state) }.distinct().singleOrNull() ?: RowStep.CHOOSE_DATABASE,
            )
        }

        /** What is put right in Troth's settings. A Troth that tells of whole folders can also open them there. */
        private val REVIEWED_IN_TROTH = setOf("suspended", "unbound-alias")

        /** Leaves out files Troth does not place, and those still waiting for an answer when others have one. */
        private fun withoutThoseSayingNothing(statuses: List<TrothStatus>): List<TrothStatus> {
            val placed = statuses.filter { it.state !in setOf("unsupported", "no-root", TrothStatus.NO_FILE) }
            return placed.filter { it.state != TrothStatus.STARTING }.ifEmpty { placed }
        }

        /** Sorted, so that the row does not change with the order in which files were opened. */
        private fun allDifferent(statuses: List<TrothStatus>, words: (TrothStatus) -> String) = statuses.map(words).distinct().sorted()

        private fun stepFor(state: String): RowStep = when (state) {
            "bound", "no-target", "unbound-alias" -> RowStep.CHOOSE_DATABASE
            // Asking again for a folder that waits for approval brings Troth forward, where it is given.
            "unbound", "pending" -> RowStep.CONNECT_FOLDER
            "unmapped", "rules-invalid", "suspended", "unavailable" -> RowStep.EXPLAIN_TARGET
            "restart-needed", TrothStatus.STOPPED -> RowStep.RESTART_CONNECTION
            TrothStatus.DISCONNECTED -> RowStep.RECONNECT_PROJECT
            TrothStatus.NOT_FOUND -> RowStep.OPEN_SETTINGS
            else -> RowStep.NOTHING
        }
    }
}
