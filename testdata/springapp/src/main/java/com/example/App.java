package com.example;

import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;

@SpringBootApplication
public class App {
    public static void main(String[] args) throws Exception {
        Class.forName("com.example.reflect.ByName");
        SpringApplication.run(App.class, args);
    }

    static String unusedStatic() { // dead
        return "x";
    }
}
