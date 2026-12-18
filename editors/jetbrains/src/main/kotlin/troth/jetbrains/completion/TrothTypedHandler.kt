package troth.jetbrains.completion

import com.intellij.codeInsight.AutoPopupController
import com.intellij.codeInsight.editorActions.TypedHandlerDelegate
import com.intellij.openapi.editor.Editor
import com.intellij.openapi.project.Project
import com.intellij.psi.PsiFile
import troth.jetbrains.HostContext
import troth.jetbrains.TrothSettings

/**
 * Opens the completion popup after a dot (and a space, when that trigger is
 * on), where automatic Troth suggestions are wanted: Troth's trigger
 * characters, which PHP strings and plain-text SQL files do not have.
 */
class TrothTypedHandler : TypedHandlerDelegate() {
    override fun checkAutoPopup(charTyped: Char, project: Project, editor: Editor, file: PsiFile): Result {
        if (charTyped != '.' && !(charTyped == ' ' && TrothSettings.get().options().spaceTrigger)) return Result.CONTINUE
        val ctx = HostContext.of(project, file, editor.caretModel.offset, editor) ?: return Result.CONTINUE
        if (TrothCompletionContributor.wanted(ctx)) AutoPopupController.getInstance(project).scheduleAutoPopup(editor)
        return Result.CONTINUE
    }
}
