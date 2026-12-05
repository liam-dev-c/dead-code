package k

import app.Main as Entry

interface Renderer {
    fun draw(): String
    fun erase() // dead
}

class Canvas : Renderer {
    override fun draw() = "x"
    override fun erase() {} // dead
}

fun render(any: Any): String = Canvas().draw()

val unusedTop = 3 // dead

class Holder { // dead
    val entry: Entry? = null
}
