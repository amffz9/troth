package troth.jetbrains

import com.intellij.testFramework.fixtures.BasePlatformTestCase

/** Which files Troth reads, and where in a program a string is. */
class TrothLanguagesTest : BasePlatformTestCase() {
    fun testLanguagesByExtension() {
        for ((name, language) in mapOf("A.java" to "java", "a.kts" to "kotlin", "A.cs" to "csharp", "a.tsx" to "typescript", "a.py" to "python", "a.go" to "go", "a.rb" to null)) {
            assertEquals(name, language, TrothFiles.languageOf(myFixture.addFileToProject(name, "").virtualFile))
        }
        assertTrue(TrothFiles.isCode("java"))
        assertFalse(TrothFiles.isCode(TrothFiles.PHP))
    }

    /** The names the language supports give their string elements. */
    fun testStringElements() {
        for (name in listOf("STRING_LITERAL", "TEXT_BLOCK_LITERAL", "REGULAR_STRING_PART", "OPEN_QUOTE", "JS:STRING_TEMPLATE_PART", "Py:SINGLE_QUOTED_STRING", "raw string")) {
            assertTrue(name, TrothStrings.isStringElement(name))
        }
        for (name in listOf("IDENTIFIER", "WHITE_SPACE", "EQ", "INTEGER_LITERAL", "END_OF_LINE_COMMENT")) {
            assertFalse(name, TrothStrings.isStringElement(name))
        }
    }

    /** Without a language support the IDE cannot say, so Troth is asked. */
    fun testInStringUnknownInPlainText() {
        val file = myFixture.configureByText("a.txt", "val q = \"SELECT 1\"")
        assertNull(TrothStrings.isString(file, 12))
    }
}
