package troth.jetbrains.intention

import com.intellij.codeInsight.hint.HintManager
import com.intellij.codeInsight.intention.IntentionAction
import com.intellij.codeInsight.intention.preview.IntentionPreviewInfo
import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.editor.Document
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.project.DumbAware
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.ReadonlyStatusHandler
import com.intellij.psi.PsiFile
import troth.jetbrains.HostContext
import troth.jetbrains.TrothProjectService
import troth.jetbrains.actions.TrothNotify
import troth.jetbrains.completion.RequestSnapshot
import troth.jetbrains.protocol.Positions
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.StarEdit

/**
 * Alt+Enter on a `*` in SQL: writes it out as the names of its columns, in
 * SQL files and in the strings of a program. Named after Troth, as the IDE's
 * own SQL support has an intention much like it.
 *
 * The IDE asks [isAvailable] with every move of the caret, so Troth is asked
 * only when the intention is chosen, and a hint says so if it has nothing.
 */
class WriteStarIntention : IntentionAction, DumbAware {
    override fun getText() = NAME

    override fun getFamilyName() = NAME

    /** The answer is waited for first; only the change itself is a write. */
    override fun startInWriteAction() = false

    /** What will be written is not known before Troth is asked. */
    override fun generatePreview(project: Project, editor: Editor, file: PsiFile): IntentionPreviewInfo = IntentionPreviewInfo.EMPTY

    override fun isAvailable(project: Project, editor: Editor, file: PsiFile?): Boolean {
        val context = HostContext.ofEditor(project, editor) ?: return false
        return touchesStar(context.document.immutableCharSequence, context.offset) &&
            TrothProjectService.get(project).statusOf(context.file).state == "bound" &&
            context.inString() != false
    }

    override fun invoke(project: Project, editor: Editor, file: PsiFile?) {
        val context = HostContext.ofEditor(project, editor) ?: return
        val host = context.editor ?: return
        val service = TrothProjectService.get(project)
        val uri = service.ensureOpen(context.file) ?: return
        val session = TrothNotify.sessionOrSay(project) ?: return
        val asked = RequestSnapshot.of(context)
        session.writeStarOut(uri, Positions.positionAt(asked.text, asked.offset)).future.whenComplete { answer, error ->
            ApplicationManager.getApplication().invokeLater({
                if (host.isDisposed) return@invokeLater
                val edit = StarEdit.fromJson(answer)
                when {
                    error != null -> say(host, whyNot(error))
                    edit == null -> say(host, NOTHING_TO_WRITE)
                    // The user may be asked to make the file writable, so the text is compared only after that.
                    !ReadonlyStatusHandler.ensureDocumentWritable(project, asked.document) -> Unit
                    asked.changed || service.versionOf(uri) != edit.version -> say(host, TEXT_CHANGED)
                    else -> write(project, asked.document, edit)
                }
            }, project.disposed)
        }
    }

    /** Makes the change, as one undo step. */
    private fun write(project: Project, document: Document, edit: StarEdit) =
        WriteCommandAction.runWriteCommandAction(project, NAME, null, { replace(document, edit) })

    /** From the last to the first, so that the places of the others stay right. */
    private fun replace(document: Document, edit: StarEdit) {
        val text = document.immutableCharSequence
        for ((range, newText) in edit.replacements.sortedByDescending { Positions.offsetOf(text, it.range.start) }) {
            document.replaceString(Positions.offsetOf(text, range.start), Positions.offsetOf(text, range.end), newText)
        }
    }

    private fun say(editor: Editor, text: String) = HintManager.getInstance().showInformationHint(editor, text)

    private fun whyNot(error: Throwable): String {
        val cause = error.cause ?: error
        val isUnknown = cause is ResponseError && cause.code == ResponseError.METHOD_NOT_FOUND
        return if (isUnknown) "Update Troth to write a * out." else TrothNotify.messageOf(error)
    }

    companion object {
        const val NAME = "Troth: Write * out as column names"
        private const val NOTHING_TO_WRITE = "Nothing was written: this * does not stand for columns, or Troth does not know them all as they are now."
        private const val TEXT_CHANGED = "The text has changed since Troth was asked, so the * was left alone. Try again."

        /** Whether the caret stands before or after a `*` that is not part of a comment's mark. */
        internal fun touchesStar(text: CharSequence, caret: Int): Boolean = listOf(caret - 1, caret).any { at ->
            text.getOrNull(at) == '*' && text.getOrNull(at - 1) != '/' && text.getOrNull(at + 1) != '/'
        }
    }
}
