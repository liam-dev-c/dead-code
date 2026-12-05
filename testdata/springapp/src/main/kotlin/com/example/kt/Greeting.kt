package com.example.kt

import com.example.usecase.JavaBean
import java.time.Clock
import org.springframework.stereotype.Component
import org.springframework.web.bind.annotation.GetMapping
import org.springframework.web.bind.annotation.RequestParam
import org.springframework.web.bind.annotation.RestController

@Component
class GreetingService(private val formatter: Formatter, private val unusedDep: Clock) { // dead:high
    fun greet(name: String) = formatter.format(name) + formatter()

    fun neverCalled() = "x" // dead
}

class Formatter {
    fun format(s: String) = s.uppercase()

    operator fun invoke() = 1
}

data class Point(val x: Int, val y: Int) // dead:low

object Registry {
    fun register() {}

    fun unused() {} // dead
}

@RestController
class GreetingController(private val service: GreetingService) {
    @GetMapping("/greet")
    fun greet(@RequestParam name: String, bean: JavaBean): Map<String, Any> {
        Registry.register()
        val p = Point(1, 2)
        return mapOf("g" to service.greet(name), "x" to p.x, "n" to bean.name, "k" to K)
    }

    companion object {
        const val K = 1
        const val UNUSED = 2 // dead
    }
}

class Config {
    val timeout = 5
    val unusedProp = 6 // dead
}

fun topLevelUnused() = 1 // dead

private fun privateUnused() = 2 // dead

interface Shape { // dead
    fun area(): Double
}
