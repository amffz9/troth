package troth.jetbrains.completion

import com.intellij.codeInsight.completion.InsertHandler
import com.intellij.codeInsight.completion.InsertionContext
import com.intellij.codeInsight.lookup.LookupElement
import com.intellij.codeInsight.lookup.LookupElementBuilder
import com.intellij.icons.AllIcons
import com.intellij.injected.editor.EditorWindow
import com.intellij.openapi.editor.Document
import javax.swing.Icon
import troth.jetbrains.HostContext
import troth.jetbrains.protocol.EditPlan
import troth.jetbrains.protocol.Positions
import troth.jetbrains.protocol.TrothItem

/** The host document as it was when Troth was asked. */
class RequestSnapshot(val document: Document, val text: CharSequence, val stamp: Long, val offset: Int) {
    companion object {
        fun of(ctx: HostContext) = RequestSnapshot(ctx.document, ctx.document.immutableCharSequence, ctx.document.modificationStamp, ctx.offset)
    }

    val changed: Boolean get() = document.modificationStamp != stamp
}

/** Marks Troth's items, for tests and for anyone who looks. */
class TrothLookupObject(val item: TrothItem)

object TrothLookup {
    /** The lookup element of one item; its insert applies Troth's own edit. */
    fun element(item: TrothItem, snap: RequestSnapshot): LookupElement {
        var b = LookupElementBuilder.create(TrothLookupObject(item), item.filterText.ifEmpty { item.label })
            .withPresentableText(item.label)
            .withTailText(item.tailText, true)
            .withTypeText(item.typeText, true)
            .withIcon(icon(item.kind))
            .withCaseSensitivity(false)
        if (item.edit != null) b = b.withInsertHandler(ApplyTrothEdit(item, snap))
        return b
    }

    /**
     * The text the user has typed of the name: from where Troth's edit starts
     * to the cursor. Empty when that is not a plain word (an escape, a quote).
     */
    fun prefix(item: TrothItem, snap: RequestSnapshot): String {
        val edit = item.edit ?: return ""
        val from = Positions.offsetOf(snap.text, edit.range.start)
        if (from > snap.offset) return ""
        val p = snap.text.subSequence(from, snap.offset).toString()
        return if (p.all { it.isLetterOrDigit() || it == '_' || it == '@' || it == '#' || it == '$' }) p else ""
    }

    private fun icon(kind: Int): Icon = when (kind) {
        5 -> AllIcons.Nodes.Field
        7 -> AllIcons.Nodes.DataTables
        8 -> AllIcons.Nodes.DataTables
        3, 2 -> AllIcons.Nodes.Function
        9, 19 -> AllIcons.Nodes.Folder
        6 -> AllIcons.Nodes.Variable
        14 -> AllIcons.Nodes.Tag
        else -> AllIcons.Nodes.Property
    }
}

/**
 * Applies the text edit Troth returned instead of the lookup string: it is
 * escaped for the literal's quoting form and confined to one literal. The
 * edit was worked out for the text at the request; the IDE's own insertion
 * is taken back first, and when the text differs from the request's in any
 * other place the edit is not applied.
 */
class ApplyTrothEdit(private val item: TrothItem, private val snap: RequestSnapshot) : InsertHandler<LookupElement> {
    override fun handleInsert(context: InsertionContext, element: LookupElement) {
        val edit = item.edit ?: return
        val host = HostContext.hostDocument(context.document)
        if (host !== snap.document) return
        val from = HostContext.hostOffset(context.document, context.startOffset)
        val to = HostContext.hostOffset(context.document, context.tailOffset)
        val restore = EditPlan.restore(snap.text, host.immutableCharSequence, from, to) ?: return
        val editFrom = Positions.offsetOf(snap.text, edit.range.start)
        val editTo = Positions.offsetOf(snap.text, edit.range.end).coerceAtLeast(editFrom)
        host.replaceString(from, to, restore)
        host.replaceString(editFrom, editTo, edit.newText)
        val hostEditor = (context.editor as? EditorWindow)?.delegate ?: context.editor
        hostEditor.caretModel.moveToOffset(editFrom + edit.newText.length)
    }
}
