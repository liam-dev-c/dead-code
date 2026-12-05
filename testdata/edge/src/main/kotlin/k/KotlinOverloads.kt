package k

object KotlinOverloads {
    // Called from Java with one argument; the default makes that legal.
    fun greet(name: String, punctuation: String = "!") = name + punctuation

    fun greet() = "hi" // dead

    fun each(items: List<Int>, action: (Int) -> Unit) = items.forEach(action)

    fun each(items: List<Int>) = Unit // dead

    fun join(vararg parts: String) = parts.joinToString()

    fun join(separator: Char, first: String, second: String) = "" // dead
}

fun useOverloads() {
    KotlinOverloads.each(listOf(1)) { println(it) }
    KotlinOverloads.join("a", "b", "c", "d")
}
