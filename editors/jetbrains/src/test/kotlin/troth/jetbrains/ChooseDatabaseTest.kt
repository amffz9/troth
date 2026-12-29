package troth.jetbrains

import com.intellij.openapi.actionSystem.ActionManager
import com.intellij.openapi.actionSystem.ActionUiKind
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.DataContext
import com.intellij.openapi.actionSystem.DefaultActionGroup
import com.intellij.openapi.actionSystem.Separator
import com.intellij.openapi.actionSystem.ToggleAction
import com.intellij.openapi.actionSystem.impl.SimpleDataContext
import com.intellij.openapi.vfs.VirtualFile
import troth.jetbrains.actions.ChooseDatabaseGroup
import troth.jetbrains.actions.ChooseDialectGroup
import troth.jetbrains.actions.RuleFile
import troth.jetbrains.protocol.FileUris
import troth.jetbrains.protocol.PathParam
import troth.jetbrains.protocol.WorkspaceFolder

/** The submenu "Troth Database" on files and folders of the project view, against the stub. */
class ChooseDatabaseTest : TrothPlatformTestBase() {
    private val group get() = ActionManager.getInstance().getAction("Troth.ChooseDatabase") as ChooseDatabaseGroup

    private fun event(action: AnAction, vararg files: VirtualFile): AnActionEvent {
        val context: DataContext = SimpleDataContext.builder().add(CommonDataKeys.PROJECT, project).add(CommonDataKeys.VIRTUAL_FILE_ARRAY, arrayOf(*files)).build()
        return AnActionEvent.createEvent(action, context, null, "test", ActionUiKind.NONE, null)
    }

    private fun rows(vararg files: VirtualFile) = group.getChildren(event(group, *files)).toList()

    private fun textOf(action: AnAction) = (action as? Separator)?.text ?: action.templatePresentation.text

    private fun isTicked(action: AnAction, vararg files: VirtualFile) = (action as ToggleAction).isSelected(event(action, *files))

    fun testAClosedFolderGetsAnApprovedDatabaseAndLosesItAgain() {
        val file = myFixture.addFileToProject("reports/daily.sql", "SELECT 1").virtualFile
        val folder = file.parent
        waitFor("the link") { service.linkStatus.state == "running" }
        var rows = rows(folder)
        assertEquals(
            listOf("reports/: Now Local SQL / Billing, from the default approved in Troth", "Billing  (also reads Reports · default)", "old_archive  (alias old · read-only)", null, "Other Database…"),
            rows.map(::textOf),
        )
        assertFalse(isTicked(rows[2], folder))

        rows[2].actionPerformed(event(rows[2], folder))
        waitFor("the choice") { isTicked(rows(folder)[2], folder) }
        rows = rows(folder)
        assertEquals("Clear Choice (then Local SQL / Billing)", textOf(rows[4]))
        assertFalse(rows(file, folder).any { textOf(it) == "Share with Team…" })
        // The file beside it has no tick, and neither has a selection of both.
        assertFalse(isTicked(rows(file)[2], file))
        assertFalse(isTicked(rows(file, folder)[2], file, folder))

        // The ticked one again, as well as Clear Choice, takes it away.
        rows[2].actionPerformed(event(rows[2], folder))
        waitFor("no choice") { !isTicked(rows(folder)[2], folder) }
        assertFalse(service.uriIfOpen(file) != null)
    }

    fun testARuleIsWrittenOnlyToTheFileItWasMadeFrom() {
        val root = java.nio.file.Files.createTempDirectory("troth-rules")
        try {
            val rules = RuleFile(WorkspaceFolder(FileUris.fromPath(root.toString().replace('\\', '/')), "rules"))
            assertNull(rules.read())
            assertNotNull(rules.write(project, null, "\uFEFF# one\r\n"))
            assertEquals("\uFEFF# one\r\n", rules.read())
            assertNull("made from no file, but there is one", rules.write(project, null, "# two"))
            assertNull("made from another text", rules.write(project, "# other", "# two"))
            assertEquals("\uFEFF# one\r\n", rules.read())
        } finally {
            root.toFile().deleteRecursively()
        }
    }

    fun testADialectIsKeptForTheChosenPathsAndSentToTroth() {
        val file = myFixture.addFileToProject("reports/daily.sql", "SELECT 1").virtualFile
        val paths = listOf(file, file.parent).map { PathParam(TrothFiles.uri(it), it.isDirectory) }
        val dialects = ChooseDialectGroup(paths).getChildren(null).associateBy(::textOf)
        val none = dialects.getValue("By Folder or Text")
        val postgres = dialects.getValue("PostgreSQL")
        assertTrue(isTicked(none))
        postgres.actionPerformed(event(postgres))
        assertTrue(isTicked(postgres))
        assertFalse(isTicked(none))
        val sent = TrothSettings.get().options().toJson()["dialects"]
        assertEquals(paths.map { mapOf("uri" to it.uri, "dialect" to "postgres") }, sent)
        none.actionPerformed(event(none))
        assertTrue(TrothSettings.get().dialects.isEmpty())
    }

    fun testTheMenuIsInTheProjectViewAndOffWhenDisconnected() {
        val folder = myFixture.addFileToProject("reports/daily.sql", "SELECT 1").virtualFile.parent
        val manager = ActionManager.getInstance()
        for (menu in listOf("ProjectViewPopupMenu", "EditorTabPopupMenu")) {
            val items = (manager.getAction(menu) as DefaultActionGroup).getChildActionsOrStubs().mapNotNull(manager::getId)
            assertTrue("$menu: $items", "Troth.ChooseDatabase" in items)
        }
        val on = event(group, folder)
        group.update(on)
        assertTrue(on.presentation.isEnabledAndVisible)
        service.disconnect()
        val off = event(group, folder)
        group.update(off)
        assertFalse(off.presentation.isEnabledAndVisible)
        service.connect()
        waitFor("the new connection") { service.isReady }
    }
}
