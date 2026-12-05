package com.example.params;

import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.MethodSource;

class ParamsTest {
    @ParameterizedTest
    @MethodSource("com.example.params.Sources#numbers")
    void accepts(int n) {}
}

class Sources {
    static int[] numbers() { return new int[] {1}; }

    static int[] letters() { return new int[] {2}; } // dead
}
