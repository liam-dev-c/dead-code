package com.example.api;

import org.springframework.web.bind.annotation.RestController;

@RestController
public class PetController implements PetApi {
    @Override
    public String listPets() {
        return format();
    }

    @Override
    public String notMapped() { // dead
        return "";
    }

    private String format() {
        return "";
    }
}
