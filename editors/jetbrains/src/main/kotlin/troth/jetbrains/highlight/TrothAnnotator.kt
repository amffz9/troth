package troth.jetbrains.highlight

import com.intellij.lang.annotation.AnnotationHolder
import com.intellij.lang.annotation.ExternalAnnotator
import com.intellij.lang.annotation.HighlightSeverity
import com.intellij.lang.injection.InjectedLanguageManager
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.util.TextRange
import com.intellij.psi.PsiFile
import java.util.concurrent.TimeUnit
import troth.jetbrains.TrothProjectService
import troth.jetbrains.protocol.Diagnostics
import troth.jetbrains.protocol.TrothSession
import troth.jetbrains.protocol.TrothWarning

/**
 * Shows Troth's warnings in the editor: the tables and columns of a file
 * that its database does not have. Troth sends them only for a file a
 * database is approved for (`textDocument/diagnostic`), so without Troth, or
 * without an approval, nothing is marked.
 *
 * The IDE calls this after its own checks, off the UI thread, each time a
 * file changes; [TrothProjectService] has it called again when an approval
 * or a database changes.
 */
class TrothAnnotator : ExternalAnnotator<TrothAnnotator.Asked, List<TrothWarning>>() {
    /** What is needed to ask: the document as Troth has it. */
    class Asked(val session: TrothSession, val uri: String, val text: CharSequence)

    override fun collectInformation(file: PsiFile, editor: Editor, hasErrors: Boolean): Asked? {
        val project = file.project
        // A PHP file is read once, as a whole: not once more for each language in it.
        val isWholeFile = file.viewProvider.getPsi(file.viewProvider.baseLanguage) === file
        if (!isWholeFile || InjectedLanguageManager.getInstance(project).isInjectedFragment(file)) return null
        val service = TrothProjectService.get(project)
        val uri = service.uriIfOpen(file.virtualFile ?: return null) ?: return null
        val session = service.session() ?: return null
        return Asked(session, uri, editor.document.immutableCharSequence)
    }

    override fun doAnnotate(asked: Asked): List<TrothWarning>? = try {
        Diagnostics.decode(asked.text, asked.session.diagnostics(asked.uri).future.get(ANSWER_MILLIS, TimeUnit.MILLISECONDS))
    } catch (_: Exception) {
        null // no answer: nothing is marked
    }

    override fun apply(file: PsiFile, warnings: List<TrothWarning>, holder: AnnotationHolder) {
        for (warning in warnings) {
            if (warning.end > file.textLength) continue // the text changed meanwhile; the IDE asks again
            holder.newAnnotation(HighlightSeverity.WARNING, "Troth: " + warning.message).range(TextRange(warning.start, warning.end)).create()
        }
    }

    private companion object {
        const val ANSWER_MILLIS = 3000L
    }
}
