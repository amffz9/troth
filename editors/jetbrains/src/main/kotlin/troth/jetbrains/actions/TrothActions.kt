package troth.jetbrains.actions

import com.intellij.ide.BrowserUtil
import com.intellij.notification.NotificationAction
import com.intellij.notification.NotificationGroupManager
import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.DataKey
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.ui.popup.JBPopupFactory
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.ui.components.JBScrollPane
import com.intellij.util.ui.JBUI
import java.util.concurrent.CompletableFuture
import java.util.concurrent.CompletionException
import java.util.concurrent.ExecutionException
import javax.swing.JTextArea
import troth.jetbrains.HostContext
import troth.jetbrains.OpenFiles
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothProjectService
import troth.jetbrains.navigation.TrothObjectFile
import troth.jetbrains.protocol.ConnectionClosed
import troth.jetbrains.protocol.Explain
import troth.jetbrains.protocol.Range
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.TrothSession
import troth.jetbrains.protocol.WorkspaceFolder
import troth.jetbrains.protocol.bool
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/** Messages and results, shown without modal dialogs. */
object TrothNotify {
    fun balloon(project: Project, text: String, type: NotificationType = NotificationType.INFORMATION) {
        NotificationGroupManager.getInstance().getNotificationGroup("Troth").createNotification(text, type).notify(project)
    }

    /** Says that Troth is not on this computer, with the page to get it from. Nothing is installed from here. */
    fun getTroth(project: Project, why: String) {
        NotificationGroupManager.getInstance().getNotificationGroup("Troth").createNotification(why, NotificationType.WARNING)
            .addAction(NotificationAction.createSimpleExpiring("Get Troth") { BrowserUtil.browse(RELEASES) })
            .notify(project)
    }

    private const val RELEASES = "https://github.com/amffz9/troth/releases"

    fun text(project: Project, title: String, text: String) {
        val area = JTextArea(text).apply {
            isEditable = false
            border = JBUI.Borders.empty(8)
            font = JBUI.Fonts.create(java.awt.Font.MONOSPACED, JBUI.Fonts.label().size)
        }
        JBPopupFactory.getInstance().createComponentPopupBuilder(JBScrollPane(area), area)
            .setTitle(title).setResizable(true).setMovable(true).setRequestFocus(true).setCancelOnClickOutside(true)
            .createPopup().showCenteredInCurrentWindow(project)
    }

    /** Runs [then] on the UI thread with the answer, or shows why there is none. */
    fun <T> answer(project: Project, future: CompletableFuture<Any?>, then: (Any?) -> T) {
        future.whenComplete { result, error ->
            ApplicationManager.getApplication().invokeLater({
                if (error == null) then(result) else balloon(project, messageOf(error), NotificationType.WARNING)
            }, project.disposed)
        }
    }

    fun messageOf(error: Throwable): String = when (val c = if (error is CompletionException || error is ExecutionException) error.cause ?: error else error) {
        is ResponseError -> when (c.code) {
            ResponseError.NOT_RUNNING -> "Troth is not running. Start Troth, then try again."
            ResponseError.CONTENT_MODIFIED -> "The file changed meanwhile; try again."
            else -> c.message ?: "Troth refused."
        }
        is ConnectionClosed -> "The Troth editor link is closed."
        else -> "Troth did not answer."
    }

    fun openObject(project: Project, trothUri: String) {
        val session = sessionOrSay(project) ?: return
        answer(project, session.openObjectInTroth(trothUri).future) { r -> delivered(project, r) }
    }

    fun delivered(project: Project, r: Any?) {
        if (!r.obj().bool("delivered")) balloon(project, "Troth's window did not take the request; is Troth open?", NotificationType.WARNING)
    }

    fun sessionOrSay(project: Project): TrothSession? {
        val service = TrothProjectService.get(project)
        return service.session() ?: run {
            balloon(project, troth.jetbrains.protocol.StatusText.advice(service.linkStatus), NotificationType.WARNING)
            null
        }
    }
}

/** The project folder selected in Troth's tool window. Actions called from there are about it, not about the open file. */
val SELECTED_FOLDER: DataKey<WorkspaceFolder> = DataKey.create("troth.selectedFolder")

/**
 * Shows an action only where it can be used. In a toolbar it stays, greyed
 * out, so that the buttons beside it do not move.
 */
internal fun offer(e: AnActionEvent, isPossible: Boolean) {
    e.presentation.isEnabled = isPossible
    e.presentation.isVisible = isPossible || e.isFromActionToolbar
}

/** The base of Troth's actions: they work on the selected file. */
abstract class TrothAction : DumbAwareAction() {
    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    protected fun fileOf(e: AnActionEvent): VirtualFile? {
        val project = e.project ?: return null
        return e.getData(CommonDataKeys.VIRTUAL_FILE)?.takeIf { TrothFiles.isTrothFile(it) || it is TrothObjectFile }
            ?: OpenFiles.of(project).selectedFiles.firstOrNull { TrothFiles.isTrothFile(it) }
    }

    /** The folder selected in the tool window, else the one that holds the file. */
    protected fun folderOf(e: AnActionEvent, service: TrothProjectService): WorkspaceFolder? = e.getData(SELECTED_FOLDER) ?: service.folderFor(fileOf(e))

    /** The folder selected in the tool window, if this Troth can say and show something of a folder as a whole. */
    protected fun knownFolderOf(e: AnActionEvent, project: Project): WorkspaceFolder? =
        e.getData(SELECTED_FOLDER)?.takeIf { TrothProjectService.get(project).statusOfFolder(it) != null }

    protected fun editorOf(e: AnActionEvent): Editor? = e.getData(CommonDataKeys.EDITOR)

    override fun update(e: AnActionEvent) {
        val project = e.project
        offer(e, project != null && enabled(e, project))
    }

    protected open fun enabled(e: AnActionEvent, project: Project): Boolean =
        !TrothProjectService.get(project).isDisconnected && fileOf(e)?.let { TrothFiles.isTrothFile(it) } == true
}

class ExplainTargetAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project) = !TrothProjectService.get(project).isDisconnected && (knownFolderOf(e, project) != null || fileToExplain(e, project) != null)

    /** Troth explains a folder as a whole; one that knows only files explains a file open in it. */
    private fun fileToExplain(e: AnActionEvent, project: Project): VirtualFile? {
        val folder = e.getData(SELECTED_FOLDER) ?: return fileOf(e)?.takeIf { TrothFiles.isTrothFile(it) }
        return TrothProjectService.get(project).openFileIn(folder)
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val session = TrothNotify.sessionOrSay(project) ?: return
        val request = knownFolderOf(e, project)?.let { session.explainFolder(it.uri) } ?: run {
            val file = fileToExplain(e, project) ?: return
            session.explainTarget(TrothProjectService.get(project).ensureOpen(file) ?: return)
        }
        TrothNotify.answer(project, request.future) { r ->
            TrothNotify.text(project, "Troth: Explain Target", Explain.target(r))
        }
    }
}

internal fun bindingAnswer(project: Project, r: Any?) {
    val m = r.obj()
    val state = m.str("state") ?: ""
    val text = m.str("reason")?.takeIf { it.isNotBlank() } ?: when (state) {
        "pending" -> "Approve this folder in Troth."
        "bound" -> "This folder is approved in Troth."
        else -> "Troth did not take the request."
    }
    TrothNotify.balloon(project, text, if (state == "pending" || state == "bound") NotificationType.INFORMATION else NotificationType.WARNING)
    TrothProjectService.get(project).refreshOpen()
}

/** Says in a balloon why Troth could not be asked. */
internal fun warn(project: Project): (String) -> Unit = { why ->
    ApplicationManager.getApplication().invokeLater({ TrothNotify.balloon(project, why, NotificationType.WARNING) }, project.disposed)
}

/**
 * Connect Folder: Troth is started if it does not run, the request is filed,
 * and Troth comes forward where the user chooses the database and approves.
 * Nothing is approved from the IDE.
 */
class BindFolderAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project) = !TrothProjectService.get(project).isDisconnected

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val service = TrothProjectService.get(project)
        val folder = folderOf(e, service) ?: return TrothNotify.balloon(project, "This project has no folder on disk.", NotificationType.WARNING)
        service.whenTrothRuns(warn(project)) { session ->
            TrothNotify.answer(project, session.requestBindingForRoot(folder.uri).future) { r -> bindingAnswer(project, r) }
        }
    }
}

/** A database for one file, chosen in Troth as with [BindFolderAction]. */
class BindFileAction : TrothAction() {
    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val file = fileOf(e) ?: return
        val service = TrothProjectService.get(project)
        val uri = service.ensureOpen(file) ?: return
        service.whenTrothRuns(warn(project)) { session ->
            TrothNotify.answer(project, session.requestBindingForFile(uri).future) { r -> bindingAnswer(project, r) }
        }
    }
}

/** Shows the object at the caret in Troth; called from the tool window, the selected folder in Troth's settings. */
class OpenInTrothAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project): Boolean {
        if (knownFolderOf(e, project) != null) return true
        val f = fileOf(e)
        return !TrothProjectService.get(project).isDisconnected && (f is TrothObjectFile || (f != null && TrothFiles.isTrothFile(f)))
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        knownFolderOf(e, project)?.let { return openFolder(project, it) }
        val file = fileOf(e) ?: return
        if (file is TrothObjectFile) return TrothNotify.openObject(project, file.trothUri)
        val editor = editorOf(e) ?: OpenFiles.of(project).selectedTextEditor ?: return
        val ctx = HostContext.ofEditor(project, editor) ?: return
        val session = TrothNotify.sessionOrSay(project) ?: return
        val uri = TrothProjectService.get(project).ensureOpen(ctx.file) ?: return
        TrothNotify.answer(project, session.openInTroth(uri, TrothFiles.position(ctx.document, ctx.offset)).future) { r -> TrothNotify.delivered(project, r) }
    }

    private fun openFolder(project: Project, folder: WorkspaceFolder) {
        val session = TrothNotify.sessionOrSay(project) ?: return
        TrothNotify.answer(project, session.openFolderInTroth(folder.uri).future) { r -> TrothNotify.delivered(project, r) }
    }
}

class PreviewStatementAction : TrothAction() {
    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val editor = editorOf(e) ?: OpenFiles.of(project).selectedTextEditor ?: return
        val ctx = HostContext.ofEditor(project, editor) ?: return
        val host = ctx.editor ?: return
        val session = TrothNotify.sessionOrSay(project) ?: return
        val uri = TrothProjectService.get(project).ensureOpen(ctx.file) ?: return
        val sel = host.selectionModel
        val range = if (sel.hasSelection()) Range(TrothFiles.position(ctx.document, sel.selectionStart), TrothFiles.position(ctx.document, sel.selectionEnd)) else null
        val position = if (range == null) TrothFiles.position(ctx.document, ctx.offset) else null
        TrothNotify.answer(project, session.previewStatement(uri, range, position, show = true).future) { r ->
            TrothNotify.text(project, "Troth: Preview Statement", Explain.preview(r))
        }
    }
}

/**
 * Disconnect Folder: asks Troth to end the folder's grant
 * (`troth/disconnectFolder`). A Troth without that method gets the project's
 * connection ended instead, which drops this editor's documents and requests
 * in Troth; the approval then stays until it is revoked in Troth.
 */
class DisconnectFolderAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project) = !TrothProjectService.get(project).isDisconnected

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val service = TrothProjectService.get(project)
        val session = service.session()
        val folder = folderOf(e, service)
        if (session == null || folder == null) return disconnectLocally(project)
        session.disconnectFolder(folder.uri).future.whenComplete { r, error ->
            ApplicationManager.getApplication().invokeLater({
                val cause = (error as? CompletionException)?.cause ?: (error as? ExecutionException)?.cause ?: error
                when {
                    error == null -> {
                        TrothNotify.balloon(project, r.obj().str("reason") ?: "Troth no longer gives names to this folder.")
                        service.refreshOpen()
                    }
                    cause is ResponseError && cause.code == ResponseError.METHOD_NOT_FOUND -> disconnectLocally(project)
                    else -> TrothNotify.balloon(project, TrothNotify.messageOf(error), NotificationType.WARNING)
                }
            }, project.disposed)
        }
    }

    private fun disconnectLocally(project: Project) {
        TrothProjectService.get(project).disconnect()
        TrothNotify.balloon(project, "This project is disconnected from Troth: Troth has its documents and requests no more. The folder's approval stays until you revoke it in Troth. Use Troth › Connect Folder to connect again.")
    }
}

class ConnectFolderAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project) = TrothProjectService.get(project).isDisconnected

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        TrothProjectService.get(project).connect()
    }
}

class StartTrothAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project): Boolean {
        val s = TrothProjectService.get(project)
        return !s.isDisconnected && (s.linkStatus.state == "not-running" || s.statusOf(fileOf(e)).state == "not-running")
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        TrothProjectService.get(project).launchTroth(warn(project))
    }
}

class RestartConnectionAction : TrothAction() {
    override fun enabled(e: AnActionEvent, project: Project) = !TrothProjectService.get(project).isDisconnected

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        TrothProjectService.get(project).restart()
    }
}
