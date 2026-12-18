package troth.jetbrains.completion

import com.intellij.codeInsight.hint.HintManager
import com.intellij.codeInsight.lookup.LookupManager
import com.intellij.openapi.actionSystem.ActionUpdateThread
import com.intellij.openapi.actionSystem.AnActionEvent
import com.intellij.openapi.actionSystem.CommonDataKeys
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.progress.EmptyProgressIndicator
import com.intellij.openapi.progress.ProgressManager
import com.intellij.openapi.project.DumbAwareAction
import com.intellij.openapi.project.Project
import com.intellij.util.concurrency.AppExecutorUtil
import troth.jetbrains.HostContext
import troth.jetbrains.TrothProjectService
import troth.jetbrains.protocol.StatusText

/**
 * Troth: Complete Here. Asks Troth only, whatever the automatic settings and
 * whichever other completion is installed, and shows Troth's items alone.
 */
class CompleteHereAction : DumbAwareAction() {
    override fun getActionUpdateThread() = ActionUpdateThread.BGT

    override fun update(e: AnActionEvent) {
        val project = e.project
        val editor = e.getData(CommonDataKeys.EDITOR)
        e.presentation.isEnabled = project != null && editor != null && HostContext.ofEditor(project, editor) != null
    }

    override fun actionPerformed(e: AnActionEvent) {
        val project = e.project ?: return
        val editor = e.getData(CommonDataKeys.EDITOR) ?: return
        run(project, editor)
    }

    companion object {
        fun run(project: Project, anyEditor: Editor) {
            val ctx = HostContext.ofEditor(project, anyEditor) ?: return
            val editor = ctx.editor ?: return
            val service = TrothProjectService.get(project)
            val snap = RequestSnapshot.of(ctx)
            AppExecutorUtil.getAppExecutorService().execute {
                val answer = ProgressManager.getInstance().runProcess<troth.jetbrains.protocol.CompletionAnswer?>({
                    service.complete(ctx, invoked = true)
                }, EmptyProgressIndicator())
                ApplicationManager.getApplication().invokeLater({
                    if (editor.isDisposed) return@invokeLater
                    when {
                        // Never show names for a text that changed while Troth worked.
                        snap.changed -> return@invokeLater
                        answer == null -> HintManager.getInstance().showInformationHint(editor, StatusText.advice(service.statusOf(ctx.file)))
                        answer.items.isEmpty() -> HintManager.getInstance().showInformationHint(editor, "Troth has no names here.")
                        else -> {
                            val elements = answer.items.map { TrothLookup.element(it, snap) }.toTypedArray()
                            val prefix = TrothLookup.prefix(answer.items.first(), snap)
                            LookupManager.getInstance(project).showLookup(editor, elements, prefix)
                        }
                    }
                }, project.disposed)
            }
        }
    }
}
