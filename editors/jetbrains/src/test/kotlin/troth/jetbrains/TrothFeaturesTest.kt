package troth.jetbrains

import troth.jetbrains.navigation.TrothDocumentationTargetProvider
import troth.jetbrains.navigation.TrothGotoDeclarationHandler
import troth.jetbrains.navigation.TrothObjectFile
import troth.jetbrains.navigation.TrothObjectNotificationProvider
import troth.jetbrains.status.TrothStatusWidget
import troth.jetbrains.stub.STUB_COLUMN
import troth.jetbrains.stub.STUB_OBJECT

/** Hover, navigation and status through the plugin's client, against the stub. */
class TrothFeaturesTest : TrothPlatformTestBase() {
    private val source = "<?php\n\$sql = 'SELECT o.${STUB_COLUMN} FROM Orders o';\n"

    fun testHoverInAPhpString() {
        myFixture.configureByText("a.php", source)
        val offset = myFixture.editor.document.text.indexOf(STUB_COLUMN) + 3
        val targets = TrothDocumentationTargetProvider().documentationTargets(myFixture.file, offset)
        assertEquals(1, targets.size)
        val html = targets.single().computeDocumentationHint()!!
        assertTrue(html, html.contains("<b>$STUB_COLUMN</b> <code>int</code>"))
        assertTrue(stubLines().toString(), stubLines().any { it.startsWith("textDocument/hover 1:") })
        // Outside the string the PHP PSI says no, and Troth is not asked.
        val before = stubLines().count { it.startsWith("textDocument/hover") }
        assertTrue(TrothDocumentationTargetProvider().documentationTargets(myFixture.file, 2).isEmpty())
        assertEquals(before, stubLines().count { it.startsWith("textDocument/hover") })
    }

    fun testGoToDeclarationOpensTheObjectReadOnly() {
        myFixture.configureByText("a.php", source)
        val offset = myFixture.editor.document.text.indexOf(STUB_COLUMN) + 3
        val element = myFixture.file.findElementAt(offset)
        val targets = TrothGotoDeclarationHandler().getGotoDeclarationTargets(element, offset, myFixture.editor)
        assertNotNull(targets)
        val file = targets!!.single().containingFile.virtualFile as TrothObjectFile
        assertEquals(STUB_OBJECT, file.trothUri)
        assertEquals("dbo.Orders", file.name)
        assertFalse(file.isWritable)
        assertTrue(file.content.toString().contains("Stub.dbo.Orders"))
        assertNotNull(TrothObjectNotificationProvider().collectNotificationData(project, file))
        assertTrue(stubLines().contains("troth/objectText"))
    }

    fun testStatusBarText() {
        myFixture.configureByText("a.php", source)
        val vf = myFixture.file.virtualFile
        service.refreshStatus(vf)
        waitFor("the status") { service.statusOf(vf).state == "bound" }
        assertEquals("Troth · Billing ▾", TrothStatusWidget.text(service.statusOf(vf)))
        assertTrue(stubLines().contains("troth/status"))
    }

    fun testDisconnectEndsTheConnection() {
        myFixture.configureByText("a.php", source)
        service.disconnect()
        waitFor("the disconnect") { !service.isReady }
        assertEquals("Troth · disconnected ▾", TrothStatusWidget.text(service.statusOf(myFixture.file.virtualFile)))
        waitFor("the stub's exit") { stubLines().contains("exit") }
        service.connect()
        waitFor("the new connection") { service.isReady }
    }
}
