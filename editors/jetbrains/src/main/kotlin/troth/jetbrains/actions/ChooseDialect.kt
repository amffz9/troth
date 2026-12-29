package troth.jetbrains.actions

import com.intellij.openapi.actionSystem.ActionGroup
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.DumbAwareToggleAction
import troth.jetbrains.TrothSettings
import troth.jetbrains.protocol.PathParam

/**
 * The submenu "SQL Dialect" of "Troth Database", for files and folders without
 * a database: how their SQL is read for colours and keywords. With a database
 * its own dialect always counts.
 */
internal class ChooseDialectGroup(paths: List<PathParam>) : ActionGroup("SQL Dialect", true), DumbAware {
    private val rows: Array<AnAction> = DIALECTS.map { (id, name) -> DialectAction(id, name, paths.map { it.uri }) }.toTypedArray()

    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun getChildren(e: AnActionEvent?): Array<AnAction> = rows

    companion object {
        /** The dialects by the names Troth knows them by (internal/editor/lsp/dialect.go). */
        private val DIALECTS = listOf(
            "" to "By Folder or Text",
            "sqlserver" to "SQL Server",
            "postgres" to "PostgreSQL",
            "mysql" to "MySQL and MariaDB",
            "sqlite" to "SQLite",
        )
    }
}

/** One dialect, ticked when all the paths have it as their own choice; "" is no choice of their own. */
private class DialectAction(private val id: String, name: String, private val uris: List<String>) : DumbAwareToggleAction(name) {
    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun isSelected(e: AnActionEvent) = uris.all { TrothSettings.get().dialects[it].orEmpty() == id }

    override fun setSelected(e: AnActionEvent, state: Boolean) = TrothSettings.get().update {
        for (uri in uris) if (id.isEmpty()) dialects.remove(uri) else dialects[uri] = id
    }
}
