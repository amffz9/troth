package troth.jetbrains.actions

import com.intellij.notification.NotificationType
import com.intellij.openapi.actionSystem.ActionGroup
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnAction
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.actionSystem.Separator
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.DumbAwareToggleAction
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.wm.StatusBar
import java.util.concurrent.CompletionException
import java.util.concurrent.ExecutionException
import troth.jetbrains.OpenFiles
import troth.jetbrains.TrothFiles
import troth.jetbrains.TrothProjectService
import troth.jetbrains.protocol.Choices
import troth.jetbrains.protocol.ChoicesText
import troth.jetbrains.protocol.PathParam
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.StatusText
import troth.jetbrains.protocol.TrothStatus

/**
 * The submenu "Troth Database" for files and folders: the databases approved
 * for the project folder, a tick at the one chosen for exactly these, and
 * what else can be done. Choosing one needs no answer in Troth, as nothing is
 * offered that was not approved. The files need not be open.
 */
class ChooseDatabaseGroup : ActionGroup(), DumbAware {
    init {
        templatePresentation.isHideGroupIfEmpty = false
        templatePresentation.isDisableGroupIfEmpty = false
    }

    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        val project = e.project
        offer(e, project != null && !TrothProjectService.get(project).isDisconnected && pathsOf(e).isNotEmpty())
    }

    override fun getChildren(e: AnActionEvent?): Array<AnAction> {
        val project = e?.project ?: return EMPTY_ARRAY
        val paths = pathsOf(e).ifEmpty { return EMPTY_ARRAY }
        return rows(project, paths).toTypedArray()
    }

    /** What the menu holds for [paths], asked of Troth now. */
    private fun rows(project: Project, paths: List<PathParam>): List<AnAction> {
        val service = TrothProjectService.get(project)
        val connect = OtherDatabaseAction("Connect a Database in Troth…", paths)
        val session = service.session() ?: return listOf(Sentence(StatusText.advice(service.linkStatus)))
        val withoutDatabase = listOf(connect, ChooseDialectGroup(paths))
        if (service.linkStatus.state == "not-running") return withoutDatabase
        val answer = try {
            Choices.fromJson(service.await(session.choices(paths), ANSWER_MILLIS))
        } catch (e: Exception) {
            return listOf(Sentence(whyNot(e)))
        }
        return when {
            answer == null -> listOf(Sentence("Troth did not answer in time. Open the menu again."))
            answer.state == "unbound" -> withoutDatabase
            answer.state != "bound" -> {
                if (answer.state == "rules-unknown") service.sendRules()
                listOf(Sentence(StatusText.advice(TrothStatus.local(answer.state, answer.reason))))
            }
            else -> databases(project, answer, paths)
        }
    }

    private fun databases(project: Project, answer: Choices, paths: List<PathParam>): List<AnAction> = buildList {
        add(Separator.create("${ChoicesText.title(answer.paths)}: ${ChoicesText.appliesNow(answer.paths)}"))
        val byConnection = answer.choices.groupBy { it.connection }
        for ((connection, choices) in byConnection) {
            if (byConnection.size > 1) add(Separator.create(connection))
            for (choice in choices) add(DatabaseAction(choice, answer.isOwn(choice), paths))
        }
        add(Separator.create())
        ChoicesText.clear(answer.paths)?.let { add(ClearChoiceAction(it, paths)) }
        share(project, answer, paths)?.let(::add)
        add(OtherDatabaseAction("Other Database…", paths))
        if (answer.paths.any { it.applies.isEmpty() }) add(ChooseDialectGroup(paths))
    }

    /** Only the own choice of a single file or folder can become a rule. */
    private fun share(project: Project, answer: Choices, paths: List<PathParam>): AnAction? {
        val path = paths.singleOrNull() ?: return null
        val own = answer.choices.find(answer::isOwn) ?: return null
        return ShareRuleAction(TrothProjectService.get(project).folderOf(path.uri) ?: return null, path, own)
    }

    companion object {
        /** How long opening the menu may wait; Troth answers from memory. */
        private const val ANSWER_MILLIS = 2000L

        /** The folder selected in the tool window, or the files and folders on disk that are selected, else the open file. */
        internal fun pathsOf(e: AnActionEvent): List<PathParam> {
            val project = e.project ?: return emptyList()
            e.getData(SELECTED_FOLDER)?.let { return listOf(PathParam(it.uri, folder = true)) }
            val selected: List<VirtualFile> = e.getData(CommonDataKeys.VIRTUAL_FILE_ARRAY)?.toList()
                ?: listOfNotNull(e.getData(CommonDataKeys.VIRTUAL_FILE) ?: OpenFiles.of(project).selectedFiles.firstOrNull())
            if (selected.any { !it.isInLocalFileSystem }) return emptyList()
            return selected.map { PathParam(TrothFiles.uri(it), it.isDirectory) }
        }

        internal fun whyNot(error: Throwable): String {
            val cause = if (error is CompletionException || error is ExecutionException) error.cause ?: error else error
            val isUnknown = cause is ResponseError && cause.code == ResponseError.METHOD_NOT_FOUND
            return if (isUnknown) "Update Troth to choose a database here" else TrothNotify.messageOf(error)
        }
    }
}

/** A line that only says something. */
private class Sentence(private val text: String) : DumbAwareAction() {
    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        e.presentation.setText(text, false)
        e.presentation.isEnabled = false
    }

    override fun actionPerformed(e: AnActionEvent) = Unit
}

/** One approved database. Ticked, it is the own choice, and choosing it again takes that away. */
private class DatabaseAction(choice: Choices.Choice, private val isOwn: Boolean, private val paths: List<PathParam>) : DumbAwareToggleAction() {
    private val id = choice.id

    init {
        // Without mnemonics: an underscore in a name is part of it.
        val facts = ChoicesText.facts(choice)
        templatePresentation.setText(if (facts.isEmpty()) choice.database else "${choice.database}  ($facts)", false)
    }

    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun isSelected(e: AnActionEvent) = isOwn

    override fun setSelected(e: AnActionEvent, state: Boolean): Unit = give(e.project ?: return, paths, if (isOwn) "" else id)
}

private class ClearChoiceAction(text: String, private val paths: List<PathParam>) : DumbAwareAction() {
    init {
        templatePresentation.setText(text, false)
    }

    override fun actionPerformed(e: AnActionEvent): Unit = give(e.project ?: return, paths, "")
}

/** Asks for a database that is not approved yet. The user chooses and approves it in Troth. */
private class OtherDatabaseAction(text: String, private val paths: List<PathParam>) : DumbAwareAction(text) {
    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        TrothProjectService.get(project).whenTrothRuns(warn(project)) { session ->
            TrothNotify.answer(project, session.requestBindingForPaths(paths).future) { r -> bindingAnswer(project, r) }
        }
    }
}

/** Gives [paths] an approved database, or with "" takes their own choice away, and says what applies then. */
private fun give(project: Project, paths: List<PathParam>, choice: String) {
    val service = TrothProjectService.get(project)
    val session = TrothNotify.sessionOrSay(project) ?: return
    session.choose(paths, choice).future.whenComplete { answer, error ->
        val now = Choices.fromJson(answer)
        ApplicationManager.getApplication().invokeLater({
            if (error != null || now == null) {
                TrothNotify.balloon(project, error?.let(ChooseDatabaseGroup::whyNot) ?: "Troth did not answer.", NotificationType.WARNING)
            } else {
                StatusBar.Info.set("Troth: ${ChoicesText.title(now.paths)}. ${ChoicesText.appliesNow(now.paths)}.", project)
                service.refreshOpen()
            }
        }, project.disposed)
    }
}
