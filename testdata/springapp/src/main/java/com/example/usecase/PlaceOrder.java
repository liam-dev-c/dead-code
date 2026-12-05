package com.example.usecase;

@UseCase
public class PlaceOrder {
    public void execute() {} // dead

    public static class Nested { // dead
    }
}
