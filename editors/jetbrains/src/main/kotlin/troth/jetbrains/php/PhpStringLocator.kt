package troth.jetbrains.php

import com.intellij.openapi.util.TextRange
import com.intellij.psi.PsiFile
import com.intellij.psi.util.PsiTreeUtil
import com.jetbrains.php.lang.PhpLanguage
import com.jetbrains.php.lang.psi.elements.StringLiteralExpression
import troth.jetbrains.TrothStringLocator

/**
 * Uses PHP's PSI only to tell whether the caret is in a string literal (single
 * or double quotes, heredoc, nowdoc). Which SQL the string holds, and what to
 * suggest, is Troth's work, exactly as from VS Code.
 */
class PhpStringLocator : TrothStringLocator {
    override fun stringAt(file: PsiFile, offset: Int): TextRange? {
        val provider = file.viewProvider
        val php = provider.getPsi(PhpLanguage.INSTANCE) ?: return null
        for (at in listOf(offset, offset - 1)) {
            if (at < 0) continue
            val element = provider.findElementAt(at, PhpLanguage.INSTANCE) ?: continue
            val literal = PsiTreeUtil.getParentOfType(element, StringLiteralExpression::class.java, false) ?: continue
            if (literal.containingFile != php) continue
            val r = literal.textRange
            // Inside: after the opening quote (or heredoc line) and not past the closing one.
            if (offset > r.startOffset && offset < r.endOffset) return r
            if (offset == r.endOffset && !closed(literal)) return r
        }
        return null
    }

    /** An unterminated literal (still being typed) runs to the end of its text. */
    private fun closed(literal: StringLiteralExpression): Boolean {
        val t = literal.text
        return when {
            t.startsWith("'") -> t.length > 1 && t.endsWith("'")
            t.startsWith("\"") -> t.length > 1 && t.endsWith("\"")
            else -> true
        }
    }
}
