package k

import k.Registry2.register

object Registry2 {
    fun register() = Unit

    fun unregister() = Unit // dead
}

fun main() {
    register()
}

class WithCompanion { // dead
    companion object {
        fun create() = WithCompanion()
    }
}

class Factory {
    companion object {
        fun make() = 1

        fun unusedMake() = 2 // dead
    }
}
