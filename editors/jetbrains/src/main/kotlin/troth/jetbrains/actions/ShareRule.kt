package troth.jetbrains.actions

import com.intellij.diff.DiffContentFactory
import com.intellij.diff.DiffManager
import com.intellij.diff.requests.SimpleDiffRequest
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.OpenFileDescriptor
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.DialogWrapper
import com.intellij.openapi.ui.InputValidator
import com.intellij.openapi.ui.Messages
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VfsUtil
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.util.ui.JBUI
import java.nio.file.Path
import java.nio.file.Paths
import javax.swing.JComponent
import troth.jetbrains.protocol.Choices
import troth.jetbrains.protocol.PathParam
import troth.jetbrains.protocol.WorkspaceFolder
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/**
 * "Share with Team…": writes the user's own choice for a file or folder as a
 * rule in `.troth/scope.toml`, which the team shares. Troth works out the new
 * text; it is shown as a difference first, and written only when the user
 * agrees and the file is still the one it was made from.
 */
internal class ShareRuleAction(private val folder: WorkspaceFolder, private val path: PathParam, private val choice: Choices.Choice) : DumbAwareAction("Share with Team…") {
    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val session = TrothNotify.sessionOrSay(project) ?: return
        val alias = askAlias(project) ?: return
        val file = RuleFile(folder)
        if (file.isUnsaved()) return TrothNotify.balloon(project, "Save .troth/scope.toml first, then share the rule.", NotificationType.WARNING)
        val before = file.read()
        TrothNotify.answer(project, session.shareRule(path, alias, before).future) { answer ->
            val after = answer.obj().str("text") ?: return@answer
            if (!ShareRuleDialog(project, before.orEmpty(), after).showAndGet()) return@answer
            val written = file.write(project, before, after)
            if (written == null) {
                TrothNotify.balloon(project, ".troth/scope.toml changed meanwhile, so nothing was written. Share the rule again.", NotificationType.WARNING)
            } else {
                OpenFileDescriptor(project, written).navigate(true)
            }
        }
    }

    /** The alias to write: the database's own, one of several, or a new one. */
    private fun askAlias(project: Project): String? {
        val aliases = choice.aliases
        return when (aliases.size) {
            1 -> aliases.single()
            0 -> Messages.showInputDialog(
                project, "A name for this database in the rules. Everyone gives it a database of their own in Troth.", TITLE, null,
                choice.database.lowercase().replace(Regex("[^a-z0-9_.-]+"), "-"), AliasValidator,
            )
            else -> Messages.showEditableChooseDialog("The alias to write in the rule:", TITLE, null, aliases.toTypedArray(), aliases.first(), AliasValidator)
        }
    }

    private object AliasValidator : InputValidator {
        override fun checkInput(text: String?) = text != null && Regex("[A-Za-z0-9_.-]+").matches(text)

        override fun canClose(text: String?) = checkInput(text)
    }
}

private const val TITLE = "Share with Team"

/** The rule file of a project folder. */
internal class RuleFile(folder: WorkspaceFolder) {
    private val root: Path = Paths.get(java.net.URI(folder.uri))

    private fun find(): VirtualFile? = LocalFileSystem.getInstance().refreshAndFindFileByNioFile(root.resolve(".troth").resolve("scope.toml"))

    fun isUnsaved(): Boolean = find()?.let(FileDocumentManager.getInstance()::isFileModified) ?: false

    /** The saved text as it is, with its byte order mark, or null when there is no file. */
    fun read(): String? = find()?.contentsToByteArray()?.toString(Charsets.UTF_8)

    /** Writes [after] when the file still reads [before]; returns the file, or null when it does not. Can be undone. */
    fun write(project: Project, before: String?, after: String): VirtualFile? = WriteCommandAction.writeCommandAction(project).withName(TITLE).compute<VirtualFile?, java.io.IOException> {
        find()?.refresh(false, false)
        if (isUnsaved() || read() != before) return@compute null
        val folder = VfsUtil.createDirectories(root.resolve(".troth").toString())
        val file = folder.findChild("scope.toml") ?: folder.createChildData(this, "scope.toml")
        file.setBinaryContent(after.toByteArray(Charsets.UTF_8))
        file
    }
}

/** The rule file as it is and as it would be, side by side. */
private class ShareRuleDialog(private val project: Project, private val before: String, private val after: String) : DialogWrapper(project) {
    init {
        title = TITLE
        setOKButtonText("Add Rule")
        init()
    }

    override fun createCenterPanel(): JComponent {
        val contents = DiffContentFactory.getInstance()
        val panel = DiffManager.getInstance().createRequestPanel(project, disposable, null)
        panel.setRequest(SimpleDiffRequest(null, contents.create(before), contents.create(after), ".troth/scope.toml now", "With the new rule"))
        return panel.component.apply { preferredSize = JBUI.size(800, 400) }
    }

    override fun createNorthPanel(): JComponent =
        com.intellij.ui.components.JBLabel("This adds a rule for everyone who works on this project. You then review it in Troth, as every change of the rules.").apply { border = JBUI.Borders.emptyBottom(8) }
}
