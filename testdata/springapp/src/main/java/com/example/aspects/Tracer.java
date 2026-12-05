package com.example.aspects;

final class Tracer {
    static void trace(Object jp) {}

    static void untrace(Object jp) {} // dead
}
